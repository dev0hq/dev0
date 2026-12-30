package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func TestUnifiedSchedulerRunsBothTasksAndBackups(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Create scheduled_jobs / scheduled_job_runs matching ServicesModule migrations.
	if _, err := st.SQL().Exec(`
		CREATE TABLE IF NOT EXISTS scheduled_jobs (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			site TEXT NOT NULL DEFAULT '',
			command TEXT NOT NULL,
			work_dir TEXT NOT NULL DEFAULT '',
			schedule TEXT NOT NULL,
			timeout_sec INTEGER NOT NULL DEFAULT 120,
			enabled INTEGER NOT NULL DEFAULT 1,
			last_run_at TEXT NOT NULL DEFAULT '',
			last_status TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS scheduled_job_runs (
			id TEXT PRIMARY KEY,
			job_id TEXT NOT NULL,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL,
			exit_code INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL,
			output TEXT NOT NULL DEFAULT ''
		);`); err != nil {
		t.Fatal(err)
	}

	taskCmd := "echo dev0-unified-ok"
	if runtime.GOOS == "windows" {
		taskCmd = "cmd /C echo dev0-unified-ok"
	}
	if _, err := st.SQL().Exec(
		`INSERT INTO scheduled_jobs (id, name, site, command, work_dir, schedule, timeout_sec, enabled) VALUES (?, ?, '', ?, ?, '* * * * *', 15, 1)`,
		"task-1", "Echo Task", taskCmd, tmp,
	); err != nil {
		t.Fatal(err)
	}

	targetSQLite := filepath.Join(tmp, "app.sqlite")
	if err := os.WriteFile(targetSQLite, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	conn := store.DBConnection{ID: "conn-u", Label: "Unified SQLite", Engine: "sqlite", FilePath: targetSQLite, Env: "local"}
	if err := st.SaveDBConnection(conn); err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(tmp, "backups")
	sched := store.DBBackupSchedule{
		ID:            "bsched-u",
		ConnectionID:  conn.ID,
		Label:         "Hourly",
		Cron:          "@hourly",
		BackupDir:     backupDir,
		Retention:     2,
		PassphraseRef: "bakpass_u",
		Enabled:       true,
	}
	if err := st.SaveDBBackupSchedule(sched); err != nil {
		t.Fatal(err)
	}

	secrets := &fakeSecretStore{values: map[string]string{"bakpass_u": "super-secret-passphrase"}}
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)

	owner := daemon.NewSchedulerOwner(true, newUnifiedJobTrigger(st, sqlMgr, secrets, nil, nil))
	backups, tasks := syncAllSchedulerJobs(owner, st)
	if len(backups) != 1 || len(tasks) != 1 {
		t.Fatalf("expected 1 backup + 1 task synced, got backups=%d tasks=%d", len(backups), len(tasks))
	}
	if got := owner.List(); len(got) != 2 {
		t.Fatalf("expected 2 jobs in unified SchedulerOwner, got %+v", got)
	}

	// Trigger both job kinds cleanly through the unified SchedulerOwner.
	bEntry, err := owner.Trigger(context.Background(), "bsched-u", "test")
	if err != nil || bEntry.Status != "ok" {
		t.Fatalf("backup trigger failed: entry=%+v err=%v", bEntry, err)
	}
	tEntry, err := owner.Trigger(context.Background(), "task-1", "test")
	if err != nil || tEntry.Status != "ok" {
		t.Fatalf("task trigger failed: entry=%+v err=%v", tEntry, err)
	}

	var runCount int
	if err := st.SQL().QueryRow(`SELECT COUNT(1) FROM scheduled_job_runs WHERE job_id = 'task-1' AND status = 'ok'`).Scan(&runCount); err != nil || runCount != 1 {
		t.Fatalf("expected 1 ok run recorded in scheduled_job_runs, got %d err=%v", runCount, err)
	}

	// Removing task prunes it from SchedulerOwner without disturbing backup job.
	if _, err := st.SQL().Exec(`DELETE FROM scheduled_jobs WHERE id = 'task-1'`); err != nil {
		t.Fatal(err)
	}
	syncAllSchedulerJobs(owner, st)
	remaining := owner.List()
	if len(remaining) != 1 || remaining[0].ID != "bsched-u" {
		t.Fatalf("expected only backup job remaining after task deletion, got %+v", remaining)
	}
}

func TestDaemonConfigReloadTogglesAllOwnershipFlags(t *testing.T) {
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.0.0-test"})
	broker := daemon.NewDBPoolBroker()
	dp := daemon.NewDataPlaneBroker(broker, false)
	hub := daemon.NewMCPHubV3(daemon.MCPHubV3Config{Owned: true, Mode: daemon.MCPModeReadOnly})
	t.Cleanup(func() { _ = hub.Stop() })

	st, _, err := hub.Start(daemon.MCPModeReadOnly, 0)
	if err != nil || !st.Running {
		t.Fatalf("hub.Start failed: st=%+v err=%v", st, err)
	}

	// Toggling MCP ownership off stops the running hub immediately without daemon restart.
	hub.SetOwned(false)
	if hub.Status().Running || hub.Status().Owned {
		t.Fatalf("expected MCP hub stopped when ownership toggled off, got %+v", hub.Status())
	}

	// Data plane toggles cleanly via SetOwned.
	dp.SetOwned(true)
	if !dp.IsOwned() {
		t.Fatal("expected data plane owned after SetOwned(true)")
	}
	dp.SetOwned(false)
	if dp.IsOwned() {
		t.Fatal("expected data plane unowned after SetOwned(false)")
	}

	// Registering IPC v8 handlers exposes mcp.hub.v4.status and dataplane.status.
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{DataPlane: dp, Broker: broker, MCP: hub}); err != nil {
		t.Fatal(err)
	}
	caps := srv.Capabilities()
	found := map[string]bool{}
	for _, c := range caps {
		found[c] = true
	}
	for _, want := range []string{"ipc.v10", "ipc.v11", "streams.credits", "dataplane.v3", "mcp.hub.v4"} {
		if !found[want] {
			t.Fatalf("missing capability %q in %v", want, caps)
		}
	}
	_ = time.Second
}
