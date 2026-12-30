package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func TestCLIV5DaemonStop(t *testing.T) {
	a, _ := newTestApp(t)
	ep := testAttachEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	stopped := make(chan struct{}, 1)
	srv := daemon.NewServer(daemon.ServerConfig{Version: AppVersion, Endpoint: ep})
	_ = srv.Register("daemon.shutdown", func(_ context.Context, _ json.RawMessage) (any, error) {
		select {
		case stopped <- struct{}{}:
		default:
		}
		return map[string]bool{"shuttingDown": true}, nil
	})
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	srvDone := make(chan error, 1)
	go func() { srvDone <- srv.Serve(srvCtx, ln) }()

	res, ok, err := a.RunCLI("daemon", []string{"stop", "--socket", ep})
	if !ok || err != nil {
		t.Fatalf("CLI daemon stop: ok=%v err=%v", ok, err)
	}
	stdout, _, code := FormatCLIResponse("daemon", res, err)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (%s)", code, string(stdout))
	}
	var env CLIEnvelope
	if jErr := json.Unmarshal(stdout, &env); jErr != nil || !env.OK || env.Version != CLIVersion {
		t.Fatalf("unexpected CLI v6 envelope: %s (err=%v)", string(stdout), jErr)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("expected daemon.shutdown RPC to be invoked")
	}
	srvCancel()
	<-srvDone //nolint:errcheck
}

func TestCLIV5DBPlanCheckCIGate(t *testing.T) {
	a, _ := newTestApp(t)
	dm := testMod[*DBModule](t, a, "database")
	if err := a.db.ApplyModuleMigrations(dm.Manifest().ID, dm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := dm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dm.Close() })

	dbFile := filepath.Join(t.TempDir(), "ci-gate.db")
	conn := store.DBConnection{
		ID:       "ci-sqlite",
		Label:    "ci-sqlite",
		Engine:   "sqlite",
		FilePath: dbFile,
		Env:      "local",
	}
	if err := a.db.SaveDBConnection(conn); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	if _, err := dm.api.RunDBQuery("seed", conn.ID, "CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT); CREATE INDEX idx_users_email ON users(email);", 100, 0); err != nil {
		t.Fatalf("seed table: %v", err)
	}

	queries := []db.PlanDriftQueryEntry{
		{Name: "by_email", SQL: "SELECT id FROM users WHERE email = 'a@b.test'"},
	}
	qFile := filepath.Join(t.TempDir(), "queries.json")
	qb, _ := json.Marshal(queries)
	if err := os.WriteFile(qFile, qb, 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := dm.api.CaptureDBPlanDriftSnapshot(conn.ID, "baseline", queries, true); err != nil {
		t.Fatalf("CaptureDBPlanDriftSnapshot: %v", err)
	}
	baseFile := filepath.Join(t.TempDir(), "baseline.json")
	if _, err := dm.api.SaveDBPlanDriftSnapshotFile(conn.ID, baseFile); err != nil {
		t.Fatalf("SaveDBPlanDriftSnapshotFile: %v", err)
	}

	// Clean baseline exits 0.
	res, ok, err := a.RunCLI("db", []string{"plan-check", "--conn", conn.ID, "--queries", qFile, "--baseline", baseFile})
	if !ok || err != nil {
		t.Fatalf("expected clean plan-check exit 0, got ok=%v err=%v", ok, err)
	}
	stdout, _, code := FormatCLIResponse("db", res, err)
	if code != 0 {
		t.Fatalf("expected code 0 for clean baseline, got %d (%s)", code, string(stdout))
	}

	// Drop index directly to simulate schema drift regression -> non-zero exit code with report data.
	sqlDB, err := sql.Open("sqlite", dbFile)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if _, err := sqlDB.ExecContext(context.Background(), "DROP INDEX idx_users_email;"); err != nil {
		_ = sqlDB.Close()
		t.Fatalf("drop index: %v", err)
	}
	_ = sqlDB.Close()
	regRes, ok, regErr := a.RunCLI("db", []string{"plan-check", "--conn", conn.ID, "--queries", qFile, "--baseline", baseFile})
	if !ok || regErr == nil {
		t.Fatalf("expected regression error from db plan-check, got ok=%v err=%v res=%+v", ok, regErr, regRes)
	}
	regOut, _, regCode := FormatCLIResponse("db", regRes, regErr)
	if regCode == 0 {
		t.Fatalf("expected non-zero CI exit code on regression, got 0 (%s)", string(regOut))
	}
	var env CLIEnvelope
	if jErr := json.Unmarshal(regOut, &env); jErr != nil || env.OK || env.Version != CLIVersion {
		t.Fatalf("unexpected regression envelope: %s (err=%v)", string(regOut), jErr)
	}
}

func TestCLIV5MailAnalyticsAndSchemaExport(t *testing.T) {
	a, _ := newTestApp(t)
	sm := testMod[*ServicesModule](t, a, "services")
	dm := testMod[*DBModule](t, a, "database")
	if err := a.db.ApplyModuleMigrations(sm.Manifest().ID, sm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := sm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sm.Close() })
	if err := a.db.ApplyModuleMigrations(dm.Manifest().ID, dm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := dm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dm.Close() })

	// Mail status + fallback start/stop lifecycle.
	if _, ok, err := a.RunCLI("mail", []string{"status"}); !ok || err != nil {
		t.Fatalf("mail status: ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.RunCLI("mail", []string{"fallback", "start", "0"}); !ok || err != nil {
		t.Fatalf("mail fallback start: ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.RunCLI("mail", []string{"fallback", "stop"}); !ok || err != nil {
		t.Fatalf("mail fallback stop: ok=%v err=%v", ok, err)
	}

	// Analytics inspect + query + export-ndjson.
	csvPath := filepath.Join(t.TempDir(), "items.csv")
	if err := os.WriteFile(csvPath, []byte("id,name\n1,alpha\n2,beta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.RunCLI("analytics", []string{"inspect", "--path", csvPath, "--format", "csv"}); !ok || err != nil {
		t.Fatalf("analytics inspect: ok=%v err=%v", ok, err)
	}
	qRes, ok, err := a.RunCLI("analytics", []string{"query", "--source", "items=" + csvPath + ":csv", "--sql", "SELECT name FROM items ORDER BY id"})
	if !ok || err != nil {
		t.Fatalf("analytics query: ok=%v err=%v", ok, err)
	}
	if ar, isAR := qRes.(db.FileAnalyticsResult); !isAR || ar.RowCount != 2 {
		t.Fatalf("unexpected analytics query result: %+v", qRes)
	}
	ndjsonOut := filepath.Join(t.TempDir(), "out.ndjson")
	if _, ok, err := a.RunCLI("analytics", []string{"export-ndjson", "--source", "items=" + csvPath + ":csv", "--sql", "SELECT * FROM items", "--out", ndjsonOut}); !ok || err != nil {
		t.Fatalf("analytics export-ndjson: ok=%v err=%v", ok, err)
	}

	// Schema list + export.
	schemasDir := filepath.Join(t.TempDir(), "schemas")
	if err := os.MkdirAll(schemasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sampleSchema := filepath.Join(schemasDir, "plugin.v8.schema.json")
	if err := os.WriteFile(sampleSchema, []byte(`{"type":"object"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exportDir := filepath.Join(t.TempDir(), "exported")
	expRes, ok, err := a.RunCLI("schema", []string{"export", "--dir", schemasDir, "--name", "plugin.v8", "--out", exportDir})
	if !ok || err != nil {
		t.Fatalf("schema export: ok=%v err=%v", ok, err)
	}
	if b, err := os.ReadFile(filepath.Join(exportDir, "plugin.v8.schema.json")); err != nil || !strings.Contains(string(b), `"object"`) {
		t.Fatalf("expected exported schema file, res=%+v err=%v", expRes, err)
	}
}

func TestCLIV5DBSubcommandPassthroughAndSymlinkRefusal(t *testing.T) {
	a, _ := newTestApp(t)
	dm := testMod[*DBModule](t, a, "database")
	if err := a.db.ApplyModuleMigrations(dm.Manifest().ID, dm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := dm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dm.Close() })

	// DBModule's `db list` must NOT be shadowed by runCLIDB's plan-check wrapper.
	if _, ok, err := a.RunCLI("db", []string{"list"}); !ok || err != nil {
		t.Fatalf("expected db list passthrough to succeed, got ok=%v err=%v", ok, err)
	}
	// Empty `db` defaults to DBModule's `list`.
	if _, ok, err := a.RunCLI("db", nil); !ok || err != nil {
		t.Fatalf("expected db (no args) passthrough to succeed, got ok=%v err=%v", ok, err)
	}
	// Unknown subcommand surfaces DBModule's error message listing all subcommands.
	if _, ok, err := a.RunCLI("db", []string{"bogus"}); !ok || err == nil || !strings.Contains(err.Error(), "databases") {
		t.Fatalf("expected DBModule unknown subcommand error, got ok=%v err=%v", ok, err)
	}

	// Verify symlink refusal on --queries and --req @file when symlink creation is supported.
	dir := t.TempDir()
	target := filepath.Join(dir, "real.json")
	if err := os.WriteFile(target, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink creation unavailable in this environment: %v", err)
	}
	if _, err := readCLIRegularFileCapped(link, maxCLIPlanQueriesBytes); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection from readCLIRegularFileCapped, got %v", err)
	}
	if _, ok, err := a.RunCLI("db", []string{"plan-check", "--conn", "ci-sqlite", "--queries", link}); !ok || err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection on --queries, got ok=%v err=%v", ok, err)
	}
	if _, ok, err := a.RunCLI("analytics", []string{"query", "--req", "@" + link}); !ok || err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection on --req @file, got ok=%v err=%v", ok, err)
	}
}

func TestDaemonMailFallbackHelpersPersistenceAndFallback(t *testing.T) {
	a, _ := newTestApp(t)
	sm := testMod[*ServicesModule](t, a, "services")
	if err := a.db.ApplyModuleMigrations(sm.Manifest().ID, sm.Migrations()); err != nil {
		t.Fatal(err)
	}
	if err := sm.Init(a.host.deps); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sm.Close() })

	_, deps, err := sm.state()
	if err != nil {
		t.Fatal(err)
	}
	// When daemon is unreachable, helpers return used=false so CLI falls back cleanly to in-process.
	deadEP := testAttachEndpoint(t)
	if _, used, derr := startSMTPFallbackPreferDaemon(deps, deadEP, "127.0.0.1", 0); used || derr != nil {
		t.Fatalf("expected clean fallback on unreachable daemon, got used=%v err=%v", used, derr)
	}

	// Spin up a minimal mock daemon exposing mail.fallback.{start,status,stop}.
	ep := testAttachEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	running := false
	srv := daemon.NewServer(daemon.ServerConfig{Version: AppVersion, Endpoint: ep})
	_ = srv.Register("mail.fallback.start", func(_ context.Context, _ json.RawMessage) (any, error) {
		running = true
		return map[string]any{"running": true, "addr": "127.0.0.1:41025", "port": 41025}, nil
	})
	_ = srv.Register("mail.fallback.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"running": running, "addr": "127.0.0.1:41025", "port": 41025}, nil
	})
	_ = srv.Register("mail.fallback.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		running = false
		return map[string]bool{"stopped": true}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	st, used, err := startSMTPFallbackPreferDaemon(deps, ep, "127.0.0.1", 0)
	if !used || err != nil || !st.Running || st.Port != 41025 {
		t.Fatalf("startSMTPFallbackPreferDaemon: st=%+v used=%v err=%v", st, used, err)
	}
	st2, used2, err2 := statusSMTPFallbackPreferDaemon(deps, ep)
	if !used2 || err2 != nil || !st2.Running {
		t.Fatalf("statusSMTPFallbackPreferDaemon: st=%+v used=%v err=%v", st2, used2, err2)
	}
	if used3, err3 := stopSMTPFallbackPreferDaemon(deps, ep); !used3 || err3 != nil {
		t.Fatalf("stopSMTPFallbackPreferDaemon: used=%v err=%v", used3, err3)
	}
	cancel()
	<-done //nolint:errcheck
}
