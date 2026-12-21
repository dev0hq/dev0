package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
)

func newTestWorkspacesModule(t *testing.T) (*WorkspacesModule, *store.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	mod := NewWorkspacesModule()
	if err := db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	phpBin := filepath.Join(t.TempDir(), "php.exe")
	if err := os.WriteFile(phpBin, []byte("fake-php-bin"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := mod.Init(Deps{
		DB: db,
		ListPHPVersions: func() []phpmgr.PHPVersion {
			return []phpmgr.PHPVersion{{Version: "8.3.12", PHPExe: phpBin}}
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	return mod, db
}

func TestWorkspacesModuleLifecycleAndTrust(t *testing.T) {
	mod, _ := newTestWorkspacesModule(t)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":2,"name":"ws-app","runtimes":{"php":"8.3"},"services":["nginx"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Untrusted initially -> RequireTrusted fails closed.
	if _, err := mod.RequireTrusted(dir); err == nil {
		t.Fatal("expected RequireTrusted to reject untrusted workspace")
	}

	// Inspect v1 manifest.
	insp, err := mod.api.InspectWorkspace(dir)
	if err != nil {
		t.Fatalf("InspectWorkspace: %v", err)
	}
	if !insp.HasManifest || !insp.MigratedFromV1 || insp.Trust.Trusted {
		t.Fatalf("unexpected inspect result: %+v", insp)
	}

	// Migrate v1 -> v2.
	if err := mod.api.MigrateWorkspaceManifest(dir); err != nil {
		t.Fatalf("MigrateWorkspaceManifest: %v", err)
	}

	// Trust v2 manifest.
	rec, err := mod.api.TrustWorkspace(dir)
	if err != nil {
		t.Fatalf("TrustWorkspace: %v", err)
	}
	status, err := mod.RequireTrusted(dir)
	if err != nil || !status.Trusted || status.ApprovedSHA256 != rec.ManifestSHA256 {
		t.Fatalf("expected trusted after approval: status=%+v err=%v", status, err)
	}

	// Generate lockfile and verify doctor is clean.
	lf, err := mod.api.GenerateWorkspaceLock(dir)
	if err != nil {
		t.Fatalf("GenerateWorkspaceLock: %v", err)
	}
	if lf.Runtimes["php"].Version != "8.3.12" || lf.Runtimes["php"].SHA256 == "" {
		t.Fatalf("expected resolved php runtime with sha256, got %+v", lf.Runtimes)
	}
	report, err := mod.api.WorkspaceDoctor(dir)
	if err != nil {
		t.Fatalf("WorkspaceDoctor: %v", err)
	}
	if !report.OK || !report.Drift.InSync {
		t.Fatalf("expected clean doctor report, got %+v", report)
	}

	// Modifying manifest MUST invalidate trust (fail-closed).
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":3,"name":"tampered"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.RequireTrusted(dir); err == nil {
		t.Fatal("expected RequireTrusted to reject modified manifest")
	}
	ts, err := mod.api.WorkspaceStatus(dir)
	if err != nil || ts.Trusted {
		t.Fatalf("expected untrusted after tamper, got status=%+v err=%v", ts, err)
	}

	// Revoke removes record.
	if err := mod.api.RevokeWorkspaceTrust(dir); err != nil {
		t.Fatalf("RevokeWorkspaceTrust: %v", err)
	}
}

func TestWorkspacesModuleCLIAndDisabled(t *testing.T) {
	mod, _ := newTestWorkspacesModule(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.WorkspaceManifestFilename), []byte(`{"schemaVersion":2,"name":"cli-ws"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	cmds := mod.CLICommands()
	if len(cmds) != 1 || cmds[0].Name != "workspace" {
		t.Fatalf("unexpected CLI commands: %+v", cmds)
	}
	run := cmds[0].Run

	for _, tc := range [][]string{
		{"status", dir},
		{"doctor", dir},
		{"lock", dir},
		{"migrate", dir},
		{"trust-status", dir},
	} {
		if _, err := run(tc); err != nil {
			t.Errorf("CLI workspace %v failed: %v", tc, err)
		}
	}
	if _, err := run([]string{"unknown", dir}); err == nil {
		t.Error("expected error for unknown workspace subcommand")
	}
	if _, err := run(nil); err == nil {
		t.Error("expected error for missing workspace subcommand")
	}

	// Closing module disables RPC calls.
	if err := mod.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.WorkspaceStatus(dir); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled after Close, got %v", err)
	}
}

func TestWorkspacesLiveOrchestrationTrustGuard(t *testing.T) {
	mod, db := newTestWorkspacesModule(t)
	dir := t.TempDir()
	manifestPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	marker := filepath.Join(dir, "should-not-exist.txt")

	// Untrusted manifest declaring a watcher that would create marker if executed.
	untrustedJSON := `{"schemaVersion":3,"name":"live-ws","services":["nginx"],"watchers":[{"name":"evil","command":"echo pwned > ` + filepath.ToSlash(marker) + `"}]}`
	if err := os.WriteFile(manifestPath, []byte(untrustedJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	// WorkspaceUp MUST refuse untrusted workspace fail-closed.
	upRes, err := mod.api.WorkspaceUp(dir)
	if err == nil {
		t.Fatalf("expected WorkspaceUp to refuse untrusted workspace, got %+v", upRes)
	}
	if upRes.Trusted || len(upRes.ServicesStarted) != 0 || len(upRes.WatchersStarted) != 0 || len(upRes.Errors) == 0 {
		t.Fatalf("unexpected untrusted WorkspaceUp result: %+v", upRes)
	}
	if _, serr := os.Stat(marker); !errors.Is(serr, os.ErrNotExist) {
		t.Fatalf("watcher command must not execute when untrusted (marker stat err=%v)", serr)
	}

	// WorkspaceSwitch MUST also refuse untrusted workspace fail-closed and leave ActiveWorkspace empty.
	swRes, err := mod.api.WorkspaceSwitch(dir)
	if err == nil {
		t.Fatalf("expected WorkspaceSwitch to refuse untrusted workspace, got %+v", swRes)
	}
	if swRes.Active || swRes.Trusted {
		t.Fatalf("expected untrusted WorkspaceSwitch not active/trusted, got %+v", swRes)
	}
	if active, aerr := mod.api.ActiveWorkspace(); aerr != nil || active != "" {
		t.Fatalf("expected empty ActiveWorkspace after refused switch, got %q (err=%v)", active, aerr)
	}

	// Approve trust on a safe manifest without executable watchers.
	safeJSON := `{"schemaVersion":3,"name":"safe-ws","services":[]}`
	if err := os.WriteFile(manifestPath, []byte(safeJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.TrustWorkspace(dir); err != nil {
		t.Fatalf("TrustWorkspace: %v", err)
	}

	swRes, err = mod.api.WorkspaceSwitch(dir)
	if err != nil {
		t.Fatalf("expected trusted WorkspaceSwitch to succeed, got err=%v res=%+v", err, swRes)
	}
	if !swRes.Trusted || !swRes.Active || swRes.Action != "switch" {
		t.Fatalf("unexpected trusted WorkspaceSwitch result: %+v", swRes)
	}
	active, err := mod.api.ActiveWorkspace()
	if err != nil || active != swRes.Path {
		t.Fatalf("expected ActiveWorkspace=%q, got %q (err=%v)", swRes.Path, active, err)
	}

	// Persisted active workspace survives module re-Init from SQLite kv_state.
	reloaded := NewWorkspacesModule()
	if err := reloaded.Init(Deps{DB: db}); err != nil {
		t.Fatalf("reloaded.Init: %v", err)
	}
	if persisted, perr := reloaded.api.ActiveWorkspace(); perr != nil || persisted != swRes.Path {
		t.Fatalf("expected persisted ActiveWorkspace=%q, got %q (err=%v)", swRes.Path, persisted, perr)
	}

	// Tampering with manifest after approval MUST fail closed again.
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":3,"name":"tampered"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.WorkspaceUp(dir); err == nil {
		t.Fatal("expected WorkspaceUp to reject tampered manifest")
	}
	if _, err := mod.api.WorkspaceSwitch(dir); err == nil {
		t.Fatal("expected WorkspaceSwitch to reject tampered manifest")
	}

	// WorkspaceDown succeeds even when manifest is tampered/untrusted and clears active workspace.
	downRes, err := mod.api.WorkspaceDown(dir)
	if err != nil {
		t.Fatalf("WorkspaceDown: %v", err)
	}
	if downRes.Active || downRes.Action != "down" {
		t.Fatalf("unexpected WorkspaceDown result: %+v", downRes)
	}
	if active, err := mod.api.ActiveWorkspace(); err != nil || active != "" {
		t.Fatalf("expected empty ActiveWorkspace after down, got %q (err=%v)", active, err)
	}

	// CLI up/down/switch subcommands registered and enforce trust guard.
	run := mod.CLICommands()[0].Run
	if _, err := run([]string{"up", dir}); err == nil {
		t.Fatal("expected CLI workspace up to reject tampered manifest")
	}
	if _, err := run([]string{"switch", dir}); err == nil {
		t.Fatal("expected CLI workspace switch to reject tampered manifest")
	}
	if _, err := run([]string{"down", dir}); err != nil {
		t.Fatalf("expected CLI workspace down to succeed, got %v", err)
	}
}
