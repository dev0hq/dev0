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
	"github.com/dev0hq/dev0/internal/workspace"
)

type fakeSecretStore struct {
	data map[string]string
}

func newFakeSecretStore() *fakeSecretStore {
	return &fakeSecretStore{data: make(map[string]string)}
}

func (f *fakeSecretStore) Set(k, v string) error { f.data[k] = v; return nil }
func (f *fakeSecretStore) Get(k string) (string, error) {
	v, ok := f.data[k]
	if !ok {
		return "", context.DeadlineExceeded
	}
	return v, nil
}
func (f *fakeSecretStore) Delete(k string) error { delete(f.data, k); return nil }

func setupDBV7Fixture(t *testing.T) (*DBAPI, *store.DB, *fakeSecretStore, string, store.DBConnection, store.DBConnection) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "dev0-v7.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	dbFile := filepath.Join(dir, "app.sqlite")
	localConn := store.DBConnection{ID: "v7-local", Label: "Local App", Engine: "sqlite", FilePath: dbFile, Env: "local"}
	prodConn := store.DBConnection{ID: "v7-prod", Label: "Prod App", Engine: "sqlite", FilePath: dbFile, Env: "production"}
	for _, c := range []store.DBConnection{localConn, prodConn} {
		if err := st.SaveDBConnection(c); err != nil {
			t.Fatalf("save conn: %v", err)
		}
	}

	secrets := newFakeSecretStore()
	bakDir := filepath.Join(dir, "backups")
	cfg := config.Defaults(config.Paths{BackupsDir: bakDir})
	cfg.SafeModeDefault = true

	mod := NewDBModule()
	deps := Deps{
		StopCtx: context.Background(),
		DB:      st,
		Secrets: secrets,
		Paths:   config.Paths{BackupsDir: bakDir},
		Config:  func() config.Config { return cfg },
		Log:     func(string, string, string) {},
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			c, ok, gerr := st.GetDBConnection(id)
			if gerr != nil || !ok {
				t.Fatalf("resolve conn %s failed", id)
			}
			return c, "", nil
		},
	}
	if err := mod.Init(deps); err != nil {
		t.Fatalf("mod.Init: %v", err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	if _, err := mod.api.RunDBQuery("", localConn.ID, `CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT); INSERT INTO customers (id, name) VALUES (1, 'Acme'), (2, 'Globex');`, 100, 0); err != nil {
		t.Fatalf("seed db: %v", err)
	}
	return mod.api, st, secrets, dir, localConn, prodConn
}

func TestDBV7FKLookupAndExplainGuards(t *testing.T) {
	api, st, _, _, localConn, prodConn := setupDBV7Fixture(t)

	fkRes, err := api.LookupDBFKValues(localConn.ID, db.FKLookupRequest{
		RefTable:  "customers",
		RefColumn: "id",
		Search:    "Ac",
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("LookupDBFKValues: %v", err)
	}
	if len(fkRes.Options) != 1 || fkRes.Options[0].Label != "Acme" {
		t.Fatalf("unexpected FK lookup result: %+v", fkRes)
	}

	// ExplainDBQueryPlan non-analyze succeeds on production.
	plan, err := api.ExplainDBQueryPlan(prodConn.ID, "", "SELECT * FROM customers", false, false)
	if err != nil {
		t.Fatalf("ExplainDBQueryPlan non-analyze on prod: %v", err)
	}
	if plan.Format != "sqlite" || plan.Analyzed {
		t.Fatalf("unexpected plan: %+v", plan)
	}

	// ExplainDBQueryPlan analyze=true MUST require confirmProd=true on production (including prod-* / prod_* variants).
	if _, err := api.ExplainDBQueryPlan(prodConn.ID, "", "SELECT * FROM customers", true, false); err == nil {
		t.Fatal("expected confirmProd guard when analyze=true on production connection")
	}
	for _, env := range []string{"prod", "prod-us", "prod_main", "production-eu"} {
		variant := prodConn
		variant.ID = "v7-" + env
		variant.Env = env
		if err := st.SaveDBConnection(variant); err != nil {
			t.Fatalf("save variant %s: %v", env, err)
		}
		if _, err := api.ExplainDBQueryPlan(variant.ID, "", "SELECT * FROM customers", true, false); err == nil {
			t.Fatalf("expected confirmProd guard for env=%q when analyze=true", env)
		}
	}

	// Confirmed analyze succeeds and rolls back.
	analyzed, err := api.ExplainDBQueryPlan(prodConn.ID, "", "SELECT * FROM customers", true, true)
	if err != nil {
		t.Fatalf("ExplainDBQueryPlan analyze confirmed: %v", err)
	}
	if !analyzed.Analyzed || !analyzed.RolledBack {
		t.Fatalf("expected analyzed+rolledBack, got %+v", analyzed)
	}
}

func TestDBV7WorkspaceSQLQueries(t *testing.T) {
	api, _, _, dir, _, _ := setupDBV7Fixture(t)
	projectDir := filepath.Join(dir, "repo")
	if err := workspace.Validate(projectDir); err == nil {
		t.Fatalf("expected empty projectDir to fail manifest validate")
	}
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatalf("mkdir projectDir: %v", err)
	}

	saved, err := api.SaveWorkspaceSQLQuery(projectDir, workspace.WorkspaceSQLQuery{
		Name:       "VIP Customers",
		Connection: "Local App",
		SQL:        "SELECT id, name FROM customers ORDER BY id;",
	})
	if err != nil {
		t.Fatalf("SaveWorkspaceSQLQuery: %v", err)
	}

	list, err := api.ListWorkspaceSQLQueries(projectDir)
	if err != nil || len(list) != 1 || list[0].FileName != saved.FileName {
		t.Fatalf("unexpected ListWorkspaceSQLQueries result: list=%+v err=%v", list, err)
	}

	if err := api.DeleteWorkspaceSQLQuery(projectDir, "../outside.sql"); err == nil {
		t.Fatal("expected path traversal rejection on DeleteWorkspaceSQLQuery")
	}
	if err := api.DeleteWorkspaceSQLQuery(projectDir, saved.FileName); err != nil {
		t.Fatalf("DeleteWorkspaceSQLQuery: %v", err)
	}
}

func TestDBV7BackupSchedulesNoPlaintextAndRunNow(t *testing.T) {
	api, st, secrets, dir, localConn, _ := setupDBV7Fixture(t)
	pass := "very-secret-schedule-pass-987!"

	// Reject new schedule without passphrase.
	if _, err := api.SaveDBBackupSchedule(store.DBBackupSchedule{
		ConnectionID: localConn.ID,
		Cron:         "@daily",
		BackupDir:    filepath.Join(dir, "backups"),
		Retention:    3,
		Enabled:      true,
	}, ""); err == nil {
		t.Fatal("expected error for new schedule without passphrase")
	}

	saved, err := api.SaveDBBackupSchedule(store.DBBackupSchedule{
		ConnectionID: localConn.ID,
		Label:        "Daily Local",
		Cron:         "@daily",
		BackupDir:    filepath.Join(dir, "backups"),
		Retention:    3,
		Enabled:      true,
	}, pass)
	if err != nil {
		t.Fatalf("SaveDBBackupSchedule: %v", err)
	}
	if !strings.HasPrefix(saved.PassphraseRef, "bakpass_") {
		t.Fatalf("expected opaque bakpass_ keyring ref, got %q", saved.PassphraseRef)
	}
	if secrets.data[saved.PassphraseRef] != pass {
		t.Fatal("expected passphrase stored in keyring secret store")
	}

	// Ensure SQLite stores zero plaintext passphrase.
	var storedRef string
	if err := st.SQL().QueryRow(`SELECT passphrase_ref FROM db_backup_schedules WHERE id = ?`, saved.ID).Scan(&storedRef); err != nil {
		t.Fatalf("query db_backup_schedules: %v", err)
	}
	if strings.Contains(storedRef, pass) || storedRef != saved.PassphraseRef {
		t.Fatalf("unexpected passphrase_ref in sqlite: %q", storedRef)
	}

	list, err := api.ListDBBackupSchedules(localConn.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListDBBackupSchedules: list=%+v err=%v", list, err)
	}

	runRes, err := api.RunDBBackupScheduleNow(saved.ID)
	if err != nil {
		t.Fatalf("RunDBBackupScheduleNow: %v", err)
	}
	if !strings.HasSuffix(runRes.FileName, ".sql.gz.enc") || runRes.Rows != 2 {
		t.Fatalf("unexpected backup run result: %+v", runRes)
	}

	// Verify status updated.
	updated, ok, err := st.GetDBBackupSchedule(saved.ID)
	if err != nil || !ok || updated.LastStatus != "ok" || updated.LastBackup != runRes.FileName {
		t.Fatalf("expected schedule status ok, got ok=%v sched=%+v err=%v", ok, updated, err)
	}

	// Delete removes both row and OS keyring entry.
	if err := api.DeleteDBBackupSchedule(saved.ID); err != nil {
		t.Fatalf("DeleteDBBackupSchedule: %v", err)
	}
	if _, exists := secrets.data[saved.PassphraseRef]; exists {
		t.Fatal("expected DeleteDBBackupSchedule to delete keyring secret")
	}
}
