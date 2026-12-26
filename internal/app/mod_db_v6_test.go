package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func setupDBV6Fixture(t *testing.T) (*DBModule, *DBAPI, string, store.DBConnection, store.DBConnection, store.DBConnection, store.DBConnection, *[]string) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "dev0-v6-test.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	srcFile := filepath.Join(dir, "src.sqlite")
	tgtFile := filepath.Join(dir, "tgt.sqlite")
	srcConn := store.DBConnection{ID: "c-src", Label: "Source App", Engine: "sqlite", FilePath: srcFile, Env: "local", Folder: "Billing"}
	tgtConn := store.DBConnection{ID: "c-tgt", Label: "Target App", Engine: "sqlite", FilePath: tgtFile, Env: "local", Folder: "Billing"}
	roConn := store.DBConnection{ID: "c-ro", Label: "RO App", Engine: "sqlite", FilePath: tgtFile, Env: "local", ReadOnly: true}
	prodConn := store.DBConnection{ID: "c-prod", Label: "Prod App", Engine: "sqlite", FilePath: tgtFile, Env: "production"}

	for _, c := range []store.DBConnection{srcConn, tgtConn, roConn, prodConn} {
		if err := st.SaveDBConnection(c); err != nil {
			t.Fatalf("save conn %s: %v", c.ID, err)
		}
	}

	var (
		mu     sync.Mutex
		events []string
	)
	cfg := config.Defaults(config.Paths{BackupsDir: dir})
	cfg.SafeModeDefault = true

	mod := NewDBModule()
	deps := Deps{
		StopCtx: context.Background(),
		DB:      st,
		Config:  func() config.Config { return cfg },
		Log:     func(string, string, string) {},
		EventsEmit: func(name string, data ...any) {
			mu.Lock()
			if name == "db:export-progress" && len(data) > 0 {
				events = append(events, name)
			}
			mu.Unlock()
		},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			c, ok, gerr := st.GetDBConnection(id)
			if gerr != nil || !ok {
				t.Fatalf("resolve conn %s failed: ok=%v err=%v", id, ok, gerr)
			}
			return c, "", nil
		},
	}
	if err := mod.Init(deps); err != nil {
		t.Fatalf("mod.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	// Seed source & target tables.
	if _, err := mod.api.RunDBQuery("", srcConn.ID, `CREATE TABLE accounts (id INTEGER PRIMARY KEY, email TEXT); INSERT INTO accounts (id, email) VALUES (1, 'a@x.com'), (2, 'b@x.com');`, 100, 0); err != nil {
		t.Fatalf("seed src: %v", err)
	}
	if _, err := mod.api.RunDBQuery("", tgtConn.ID, `CREATE TABLE accounts (id INTEGER PRIMARY KEY, email TEXT); INSERT INTO accounts (id, email) VALUES (1, 'old@x.com');`, 100, 0); err != nil {
		t.Fatalf("seed tgt: %v", err)
	}

	return mod, mod.api, dir, srcConn, tgtConn, roConn, prodConn, &events
}

func TestDBV6DataDiffSyncGuardsAndCLI(t *testing.T) {
	mod, api, _, srcConn, tgtConn, roConn, prodConn, _ := setupDBV6Fixture(t)

	diff, err := api.DiffDBTableData(srcConn.ID, tgtConn.ID, db.DataDiffOptions{Table: "accounts"})
	if err != nil {
		t.Fatalf("DiffDBTableData: %v", err)
	}
	if diff.Summary.Added != 1 || diff.Summary.Changed != 1 {
		t.Fatalf("unexpected diff summary: %+v", diff.Summary)
	}

	// ReadOnly guard.
	if err := api.ApplyDBDataSync(roConn.ID, "", diff.SyncSQL, true); err == nil {
		t.Fatal("expected read-only guard on ApplyDBDataSync")
	}
	// Production confirmation guard.
	if err := api.ApplyDBDataSync(prodConn.ID, "", diff.SyncSQL, false); err == nil {
		t.Fatal("expected prod confirmation guard on ApplyDBDataSync")
	}
	// Safe Mode guard blocks unsafe DDL inside sync statements.
	if err := api.ApplyDBDataSync(tgtConn.ID, "", []string{"DROP TABLE accounts;"}, false); err == nil {
		t.Fatal("expected Safe Mode guard to block DROP TABLE in ApplyDBDataSync")
	}
	// Valid sync succeeds.
	if err := api.ApplyDBDataSync(tgtConn.ID, "", diff.SyncSQL, false); err != nil {
		t.Fatalf("ApplyDBDataSync: %v", err)
	}

	// CLI verbs: db query (json/csv/table) & db diff.
	var dbCmd CLICommand
	for _, cmd := range mod.CLICommands() {
		if cmd.Name == "db" {
			dbCmd = cmd
			break
		}
	}
	if dbCmd.Run == nil {
		t.Fatal("missing db CLI command")
	}
	tblOut, err := dbCmd.Run([]string{"query", tgtConn.ID, "SELECT id, email FROM accounts ORDER BY id", "--format", "table"})
	if err != nil {
		t.Fatalf("cli db query table: %v", err)
	}
	if s, ok := tblOut.(string); !ok || !strings.Contains(s, "b@x.com") || !strings.Contains(s, "| id") {
		t.Fatalf("unexpected table output: %#v", tblOut)
	}
	csvOut, err := dbCmd.Run([]string{"query", tgtConn.ID, "SELECT id, email FROM accounts ORDER BY id", "--format=csv"})
	if err != nil {
		t.Fatalf("cli db query csv: %v", err)
	}
	if s, ok := csvOut.(string); !ok || !strings.Contains(s, "a@x.com") {
		t.Fatalf("unexpected csv output: %#v", csvOut)
	}
	diffOut, err := dbCmd.Run([]string{"diff", srcConn.ID, tgtConn.ID, "accounts"})
	if err != nil {
		t.Fatalf("cli db diff: %v", err)
	}
	dRes, ok := diffOut.(db.DataDiffResult)
	if !ok || dRes.Summary.Unchanged != 2 || dRes.Summary.Added != 0 || dRes.Summary.Changed != 0 {
		t.Fatalf("expected synced diff from CLI, got %#v", diffOut)
	}
}

func TestDBV6EncryptedBackupExportRestoreAndCatalogSearch(t *testing.T) {
	_, api, dir, srcConn, tgtConn, roConn, prodConn, events := setupDBV6Fixture(t)

	encPath := filepath.Join(dir, "backup.sql.gz.enc")
	pass := "v6-enc-passphrase!"

	// Reject empty passphrase & relative path.
	if _, err := api.ExportEncryptedDBBackup(srcConn.ID, db.SQLExportOptions{OutPath: encPath, IncludeCreateTable: true, IncludeData: true}, ""); err == nil {
		t.Fatal("expected error for empty passphrase")
	}
	if _, err := api.ExportEncryptedDBBackup(srcConn.ID, db.SQLExportOptions{OutPath: "relative.sql.gz.enc"}, pass); err == nil {
		t.Fatal("expected error for relative output path")
	}

	exp, err := api.ExportEncryptedDBBackup(srcConn.ID, db.SQLExportOptions{
		OutPath:            encPath,
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
	}, pass)
	if err != nil {
		t.Fatalf("ExportEncryptedDBBackup: %v", err)
	}
	if hdr, herr := api.InspectEncryptedDBBackup(encPath); herr != nil || hdr.Format != "DEV0ENC2" {
		t.Fatalf("expected DEV0ENC2 archive from ExportEncryptedDBBackup, got hdr=%+v err=%v", hdr, herr)
	}
	if exp.Format != "sql.gz.enc" || exp.Rows != 2 || exp.Bytes == 0 {
		t.Fatalf("unexpected encrypted export result: %+v", exp)
	}
	if len(*events) == 0 {
		t.Fatal("expected db:export-progress events to be emitted")
	}

	// Restore guards.
	if _, err := api.RestoreEncryptedDBBackup(roConn.ID, encPath, pass, true); err == nil {
		t.Fatal("expected read-only guard on RestoreEncryptedDBBackup")
	}
	if _, err := api.RestoreEncryptedDBBackup(prodConn.ID, encPath, pass, false); err == nil {
		t.Fatal("expected prod confirmation guard on RestoreEncryptedDBBackup")
	}
	if _, err := api.RestoreEncryptedDBBackup(tgtConn.ID, encPath, "wrong-pass", false); err == nil {
		t.Fatal("expected wrong passphrase error on RestoreEncryptedDBBackup")
	}

	rest, err := api.RestoreEncryptedDBBackup(tgtConn.ID, encPath, pass, false)
	if err != nil {
		t.Fatalf("RestoreEncryptedDBBackup: %v", err)
	}
	if rest.Statements == 0 {
		t.Fatalf("expected statements imported, got %+v", rest)
	}

	// Verify restored rows match source.
	qRes, err := api.RunDBQuery("", tgtConn.ID, "SELECT COUNT(*) FROM accounts", 10, 0)
	if err != nil || len(qRes.Rows) != 1 || qRes.Rows[0][0] != int64(2) {
		t.Fatalf("expected 2 restored rows, got res=%+v err=%v", qRes, err)
	}

	// Catalog search finds connection + table hits and respects limit cap.
	hits, err := api.SearchDBCatalog("accounts", 10)
	if err != nil {
		t.Fatalf("SearchDBCatalog: %v", err)
	}
	foundTable := false
	for _, h := range hits {
		if h.Kind == "table" && h.Name == "accounts" {
			foundTable = true
			break
		}
	}
	if !foundTable {
		t.Fatalf("expected table hit for 'accounts', got %+v", hits)
	}
	connHits, err := api.SearchDBCatalog("Billing", 500)
	if err != nil || len(connHits) == 0 || connHits[0].Kind != "connection" {
		t.Fatalf("expected Billing connection hit, got hits=%+v err=%v", connHits, err)
	}
}
