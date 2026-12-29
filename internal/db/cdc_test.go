package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestCDCSQLiteInsertUpdateDeleteAndRedaction(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cdc.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()

	if _, err := h.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT, password TEXT);
		INSERT INTO users (id, email, password) VALUES (1, 'a@b.test', 'hunter2');`); err != nil {
		t.Fatal(err)
	}

	feed, err := NewCDCFeed(CDCSourceSpec{
		SessionID:     "test-cdc",
		Engine:        "sqlite",
		Table:         "users",
		PKColumn:      "id",
		RedactSecrets: true,
	}, h, nil)
	if err != nil {
		t.Fatalf("NewCDCFeed: %v", err)
	}

	initEvs, err := feed.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("initial PollOnce: %v", err)
	}
	if len(initEvs) != 1 || initEvs[0].Op != "snapshot" || initEvs[0].Row["password"] != "[REDACTED]" {
		t.Fatalf("unexpected initial snapshot event: %+v", initEvs)
	}

	if _, err := h.Exec(`INSERT INTO users (id, email, password) VALUES (2, 'b@c.test', 's3cr3t');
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
		if ev.Row["password"] != "[REDACTED]" {
			t.Fatalf("expected password redacted in %+v", ev)
		}
	}
	if !ops["insert"] || !ops["update"] {
		t.Fatalf("expected insert and update events, got %+v", delta1)
	}

	if _, err := h.Exec(`DELETE FROM users WHERE id = 2;`); err != nil {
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
	if len(since) != 3 {
		t.Fatalf("expected 3 events after seq 1, got %d", len(since))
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
		RedactSecrets: true,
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
