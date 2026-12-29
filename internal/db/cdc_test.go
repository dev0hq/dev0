package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"

	_ "modernc.org/sqlite"
)

func boolPtr(b bool) *bool { return &b }

func TestCDCSQLiteInsertUpdateDeleteAndRedaction(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cdc.sqlite")
	reader, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	reader.SetMaxOpenConns(1)
	defer func() { _ = reader.Close() }()

	writer, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	writer.SetMaxOpenConns(1)
	defer func() { _ = writer.Close() }()

	if _, err := writer.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT, password TEXT, client_secret TEXT, auth_token TEXT);
		INSERT INTO users (id, email, password, client_secret, auth_token) VALUES (2, 'b@c.test', 'pw2', 'cs2', 'tok2');
		INSERT INTO users (id, email, password, client_secret, auth_token) VALUES (1, 'a@b.test', 'hunter2', 'cs1', 'tok1');`); err != nil {
		t.Fatal(err)
	}

	// Nil RedactSecrets must default to true (fail-closed).
	feed, err := NewCDCFeed(CDCSourceSpec{
		SessionID: "test-cdc",
		Engine:    "sqlite",
		Table:     "users",
		PKColumn:  "id",
	}, reader, nil)
	if err != nil {
		t.Fatalf("NewCDCFeed: %v", err)
	}

	initEvs, err := feed.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("initial PollOnce: %v", err)
	}
	if len(initEvs) != 2 || initEvs[0].Op != "snapshot" || initEvs[0].PK != "1" || initEvs[1].PK != "2" {
		t.Fatalf("expected PK-ordered snapshot events, got %+v", initEvs)
	}
	for _, k := range []string{"password", "client_secret", "auth_token"} {
		if initEvs[0].Row[k] != "[REDACTED]" {
			t.Fatalf("expected %s redacted by default, got %+v", k, initEvs[0].Row)
		}
	}

	// Unchanged PRAGMA data_version must short-circuit cleanly with no events.
	noop, err := feed.PollOnce(context.Background())
	if err != nil || len(noop) != 0 {
		t.Fatalf("expected short-circuit empty poll, got evs=%+v err=%v", noop, err)
	}

	if _, err := writer.Exec(`INSERT INTO users (id, email, password, client_secret, auth_token) VALUES (3, 'c@d.test', 's3cr3t', 'cs3', 'tok3');
		UPDATE users SET email = 'a2@b.test' WHERE id = 1;`); err != nil {
		t.Fatal(err)
	}
	delta1, err := feed.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("delta1 PollOnce: %v", err)
	}
	ops := map[string]bool{}
	for _, ev := range delta1 {
		ops[ev.Op] = true
		if ev.Row["password"] != "[REDACTED]" || ev.Row["client_secret"] != "[REDACTED]" {
			t.Fatalf("expected secrets redacted in %+v", ev)
		}
	}
	if !ops["insert"] || !ops["update"] {
		t.Fatalf("expected insert and update events, got %+v", delta1)
	}

	if _, err := writer.Exec(`DELETE FROM users WHERE id = 2;`); err != nil {
		t.Fatal(err)
	}
	delta2, err := feed.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("delta2 PollOnce: %v", err)
	}
	if len(delta2) != 1 || delta2[0].Op != "delete" || delta2[0].PK != "2" {
		t.Fatalf("expected delete event for pk=2, got %+v", delta2)
	}

	since := feed.EventsSince(1, 10)
	if len(since) != 4 {
		t.Fatalf("expected 4 events after seq 1, got %d", len(since))
	}
}

type fakeRedisCDCHook struct {
	called bool
}

func (f *fakeRedisCDCHook) ReadStream(_ context.Context, streamKey, lastID string, _ int64) ([]CDCEvent, string, error) {
	if f.called {
		return nil, lastID, nil
	}
	f.called = true
	return []CDCEvent{{
		Op:    "stream",
		PK:    "1700-0",
		Table: streamKey,
		Row:   map[string]any{"event": "order.created", "api_key": "k_live_123"},
	}}, "1700-0", nil
}

func TestCDCRedisStreamHookAndInputValidation(t *testing.T) {
	if _, err := NewCDCFeed(CDCSourceSpec{Engine: "sqlite", Table: "users; DROP TABLE x"}, &sql.DB{}, nil); err == nil {
		t.Fatal("expected unsafe table name to be rejected")
	}
	if _, err := NewCDCFeed(CDCSourceSpec{Engine: "redis", StreamKey: "orders"}, nil, nil); err == nil {
		t.Fatal("expected missing redis hook error")
	}

	feed, err := NewCDCFeed(CDCSourceSpec{
		Engine:        "redis",
		StreamKey:     "orders:stream",
		RedactSecrets: boolPtr(true),
	}, nil, &fakeRedisCDCHook{})
	if err != nil {
		t.Fatalf("NewCDCFeed redis: %v", err)
	}
	evs, err := feed.PollOnce(context.Background())
	if err != nil || len(evs) != 1 || evs[0].Source != "redis_stream" || evs[0].Row["api_key"] != "[REDACTED]" {
		t.Fatalf("unexpected redis stream event: evs=%+v err=%v", evs, err)
	}
	st := feed.Status()
	if st.LastCursor != "1700-0" || st.EventCount != 1 {
		t.Fatalf("unexpected status: %+v", st)
	}
}

func TestCDCTypedCursorBindingAndOptOutRedaction(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cursor.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()

	if _, err := h.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, secret_note TEXT);
		INSERT INTO items (id, name, secret_note) VALUES (2, 'two', 's2'), (10, 'ten', 's10');`); err != nil {
		t.Fatal(err)
	}
	feed, err := NewCDCFeed(CDCSourceSpec{
		Engine:        "mysql", // exercise pollSQLFallback path on sqlite-compatible placeholder "?"
		Table:         "items",
		PKColumn:      "id",
		CursorColumn:  "id",
		MaxBatch:      1,
		RedactSecrets: boolPtr(false),
	}, h, nil)
	if err != nil {
		t.Fatalf("NewCDCFeed: %v", err)
	}
	evs1, err := feed.PollOnce(context.Background())
	if err != nil || len(evs1) != 1 || evs1[0].PK != "2" {
		t.Fatalf("expected first row id=2, got evs=%+v err=%v", evs1, err)
	}
	if evs1[0].Row["secret_note"] != "s2" {
		t.Fatalf("expected explicit RedactSecrets=false opt-out to preserve field, got %+v", evs1[0].Row)
	}
	if reflect.TypeOf(feed.lastCursorVal).Kind() != reflect.Int64 {
		t.Fatalf("expected typed int64 cursor, got %T (%v)", feed.lastCursorVal, feed.lastCursorVal)
	}
	// Numeric comparison (10 > 2) must find row 10; string comparison ("10" > "2") would return 0 rows.
	evs2, err := feed.PollOnce(context.Background())
	if err != nil || len(evs2) != 1 || evs2[0].PK != "10" {
		t.Fatalf("expected second row id=10 via typed cursor binding, got evs=%+v err=%v", evs2, err)
	}
}
