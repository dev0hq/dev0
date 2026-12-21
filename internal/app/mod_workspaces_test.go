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
	if err := os.WriteFile(manifestPath, []byte(`{"name":"ws-app","phpVersion":"8.3","services":["nginx"]}`), 0o644); err != nil {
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
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":2,"name":"tampered"}`), 0o644); err != nil {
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
	if err := os.WriteFile(filepath.Join(dir, config.WorkspaceManifestFilename), []byte(`{"name":"cli-ws"}`), 0o644); err != nil {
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
