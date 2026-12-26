package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func TestBookmarksLosslessMigrationAndPreMigrationBackup(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dev0.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Apply v1 & v2 only, then seed legacy db_query_bookmarks rows.
	mod := NewDBModule()
	migs := mod.Migrations()
	if err := st.ApplyModuleMigrations("database", migs[:2]); err != nil {
		t.Fatalf("apply v1-v2: %v", err)
	}
	if _, err := st.SQL().Exec(`
		INSERT INTO db_query_bookmarks (id, connection_id, name, statement, created_at)
		VALUES ('qbm_1', 'c1', 'Active users', 'SELECT * FROM users WHERE active = 1', '2026-01-01T00:00:00Z'),
		       ('qbm_2', '', 'Health check', 'SELECT 1', '2026-01-02T00:00:00Z')
	`); err != nil {
		t.Fatalf("seed legacy bookmarks: %v", err)
	}

	// Now apply full migrations (including v3 lossless migration + DROP TABLE).
	if err := st.ApplyModuleMigrations("database", migs); err != nil {
		t.Fatalf("apply v3 migration: %v", err)
	}

	// Verify dev0.bak.*.bak.db pre-migration snapshot was created cleanly.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dev0.bak.") && strings.HasSuffix(e.Name(), ".bak.db") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected dev0.bak.*.bak.db pre-migration backup in %s", dir)
	}

	// Verify legacy table is gone.
	var tblCount int
	if err := st.SQL().QueryRow(`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='db_query_bookmarks'`).Scan(&tblCount); err != nil {
		t.Fatalf("check table drop: %v", err)
	}
	if tblCount != 0 {
		t.Fatalf("expected db_query_bookmarks dropped, found %d", tblCount)
	}

	// Verify rows moved losslessly into saved_queries.
	if err := mod.Init(Deps{StopCtx: context.Background(), DB: st}); err != nil {
		t.Fatalf("DBModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	queries, err := mod.api.ListSavedQueries("")
	if err != nil {
		t.Fatalf("ListSavedQueries: %v", err)
	}
	if len(queries) != 2 {
		t.Fatalf("expected 2 migrated saved queries, got %+v", queries)
	}
	for _, q := range queries {
		if q.Folder != "Migrated" {
			t.Errorf("expected Migrated folder, got %+v", q)
		}
	}
}

func TestDBAPIPinnedTransactions(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "api_tx.sqlite")
	conn := store.DBConnection{ID: "c-tx", Label: "Local SQLite", Engine: "sqlite", FilePath: dbFile}
	seedMgr := db.NewManager(nil)
	defer seedMgr.ClosePools()
	if _, err := seedMgr.ImportSQLText(conn, "", "init.sql", `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT);`); err != nil {
		t.Fatalf("seed: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "app_tx.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	mod := NewDBModule()
	if err := st.ApplyModuleMigrations("database", mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		StopCtx: context.Background(),
		DB:      st,
		Config:  func() config.Config { return config.Config{SafeModeDefault: false} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			if id == conn.ID {
				return conn, "", nil
			}
			return store.DBConnection{}, "", os.ErrNotExist
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	stTx, err := mod.api.BeginDBTx(conn.ID)
	if err != nil || !stTx.Active {
		t.Fatalf("BeginDBTx: st=%+v err=%v", stTx, err)
	}
	if _, err := mod.api.RunDBQuery("txq1", conn.ID, `INSERT INTO notes (id, body) VALUES (1, 'hello')`, 0, 0); err != nil {
		t.Fatalf("RunDBQuery in tx: %v", err)
	}
	if err := mod.api.RollbackDBTx(conn.ID); err != nil {
		t.Fatalf("RollbackDBTx: %v", err)
	}
	res, err := mod.api.RunDBQuery("txq2", conn.ID, `SELECT COUNT(*) FROM notes`, 0, 0)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != int64(0) {
		t.Fatalf("expected 0 rows after RollbackDBTx, got res=%+v err=%v", res, err)
	}
}
