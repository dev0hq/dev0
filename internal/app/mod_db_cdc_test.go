package app

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
	_ "modernc.org/sqlite"
)

type stubCDCRedisHook struct{}

func (s *stubCDCRedisHook) ReadStream(_ context.Context, streamKey, _ string, _ int64) ([]db.CDCEvent, string, error) {
	return []db.CDCEvent{{
		Op:    "stream",
		PK:    "1-0",
		Table: streamKey,
		Row:   map[string]any{"msg": "hi", "session_id": "secret-sid"},
	}}, "1-0", nil
}

func TestDBCDCSessionLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "live.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`CREATE TABLE events (id INTEGER PRIMARY KEY, name TEXT, secret TEXT);
		INSERT INTO events (id, name, secret) VALUES (1, 'boot', 'topsecret');`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	conn := store.DBConnection{ID: "sqlite-cdc", Label: "Live", Engine: "sqlite", FilePath: dbPath, Env: "local"}
	m := NewDBModule()
	if err := m.Init(Deps{ResolveConn: func(string) (store.DBConnection, string, error) { return conn, "", nil }}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		CleanupDBCDCSessions(m)
		_ = m.Close()
	}()

	st, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "sess-1",
		ConnID:         conn.ID,
		Table:          "events",
		PKColumn:       "id",
		PollIntervalMs: 5000,
	})
	if err != nil {
		t.Fatalf("StartDBCDCSession: %v", err)
	}
	if st.SessionID != "sess-1" || st.Engine != "sqlite" {
		t.Fatalf("unexpected status: %+v", st)
	}

	if list := m.api.ListDBCDCSessions(); len(list) != 1 {
		t.Fatalf("expected 1 active CDC session, got %d", len(list))
	}

	if _, err := m.api.PollDBCDCSession("sess-1"); err != nil {
		t.Fatalf("PollDBCDCSession: %v", err)
	}
	evs, err := m.api.ListDBCDCEvents("sess-1", 0, 10)
	if err != nil || len(evs) == 0 || evs[0].Row["secret"] != "[REDACTED]" {
		t.Fatalf("expected default redaction on omitted RedactSecrets, got evs=%+v err=%v", evs, err)
	}
	if err := m.api.StopDBCDCSession("sess-1"); err != nil {
		t.Fatalf("StopDBCDCSession: %v", err)
	}
	if list := m.api.ListDBCDCSessions(); len(list) != 0 {
		t.Fatalf("expected 0 active CDC sessions after stop, got %d", len(list))
	}
}

func TestDBCDCSessionCapAndRedisHook(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cap.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`CREATE TABLE events (id INTEGER PRIMARY KEY, name TEXT);`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	conn := store.DBConnection{ID: "sqlite-cap", Label: "Cap", Engine: "sqlite", FilePath: dbPath, Env: "local"}
	m := NewDBModule()
	if err := m.Init(Deps{ResolveConn: func(string) (store.DBConnection, string, error) { return conn, "", nil }}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		CleanupDBCDCSessions(m)
		_ = m.Close()
	}()

	RegisterDBCDCRedisHook(m, &stubCDCRedisHook{})
	st, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "redis-1",
		StreamKey:      "orders:stream",
		PollIntervalMs: 5000,
	})
	if err != nil || st.Source != "redis_stream" {
		t.Fatalf("expected redis CDC session, got st=%+v err=%v", st, err)
	}
	res, err := m.api.PollDBCDCSession("redis-1")
	if err != nil || len(res.Events) == 0 || res.Events[0].Row["session_id"] != "[REDACTED]" {
		t.Fatalf("expected redacted redis stream event, got res=%+v err=%v", res, err)
	}

	for i := 1; i < maxActiveCDCSessions; i++ {
		if _, err := m.api.StartDBCDCSession(DBCDCStartRequest{
			SessionID:      fmt.Sprintf("s-%d", i),
			ConnID:         conn.ID,
			Table:          "events",
			PollIntervalMs: 5000,
		}); err != nil {
			t.Fatalf("StartDBCDCSession #%d failed unexpectedly: %v", i, err)
		}
	}
	if _, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "overflow",
		ConnID:         conn.ID,
		Table:          "events",
		PollIntervalMs: 5000,
	}); err == nil {
		t.Fatal("expected max active CDC session cap error")
	}
	// Replacing an existing session ID must still succeed at cap.
	if _, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "s-1",
		ConnID:         conn.ID,
		Table:          "events",
		PollIntervalMs: 5000,
	}); err != nil {
		t.Fatalf("expected replacing existing session at cap to succeed, got %v", err)
	}
	// Wait for initial PollOnce on every session so background database/sql openers finish before TempDir cleanup.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		allPolled := true
		for _, s := range m.api.ListDBCDCSessions() {
			if s.LastPollAtMs == 0 {
				allPolled = false
				break
			}
		}
		if allPolled {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
}
