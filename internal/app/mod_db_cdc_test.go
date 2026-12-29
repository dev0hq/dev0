package app

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
	_ "modernc.org/sqlite"
)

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
		RedactSecrets:  true,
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
	if err := m.api.StopDBCDCSession("sess-1"); err != nil {
		t.Fatalf("StopDBCDCSession: %v", err)
	}
	if list := m.api.ListDBCDCSessions(); len(list) != 0 {
		t.Fatalf("expected 0 active CDC sessions after stop, got %d", len(list))
	}
}
