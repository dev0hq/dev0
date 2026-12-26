package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/nodemgr"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/workspace"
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
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":8,"name":"ws-app","runtimes":{"php":"8.3"},"services":["nginx"]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Untrusted initially -> RequireTrusted fails closed.
	if _, err := mod.RequireTrusted(dir); err == nil {
		t.Fatal("expected RequireTrusted to reject untrusted workspace")
	}

	// Inspect v8 manifest (canonical, no migration needed).
	insp, err := mod.api.InspectWorkspace(dir)
	if err != nil {
		t.Fatalf("InspectWorkspace: %v", err)
	}
	if !insp.HasManifest || insp.NeedsMigration || insp.Trust.Trusted {
		t.Fatalf("unexpected inspect result: %+v", insp)
	}

	// Migrate on canonical v8 manifest is a no-op.
	if err := mod.api.MigrateWorkspaceManifest(dir); err != nil {
		t.Fatalf("MigrateWorkspaceManifest: %v", err)
	}
	inspV8, err := mod.api.InspectWorkspace(dir)
	if err != nil || !inspV8.HasManifest || inspV8.NeedsMigration {
		t.Fatalf("expected v8 manifest without NeedsMigration after migrate, got %+v err=%v", inspV8, err)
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

	// Generate path-free v2 lockfile and verify doctor is clean.
	lf, err := mod.api.GenerateWorkspaceLock(dir)
	if err != nil {
		t.Fatalf("GenerateWorkspaceLock: %v", err)
	}
	if lf.Version != workspace.LockfileVersion || !lf.Portable || lf.Runtimes["php"].Version != "8.3.12" || lf.Runtimes["php"].Path != "" {
		t.Fatalf("expected path-free v2 lockfile with php 8.3.12, got %+v", lf)
	}
	report, err := mod.api.WorkspaceDoctor(dir)
	if err != nil {
		t.Fatalf("WorkspaceDoctor: %v", err)
	}
	if !report.OK || !report.Drift.InSync {
		t.Fatalf("expected clean doctor report, got %+v", report)
	}

	// Modifying manifest MUST invalidate trust (fail-closed).
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":8,"name":"tampered"}`), 0o644); err != nil {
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
	if err := os.WriteFile(filepath.Join(dir, config.WorkspaceManifestFilename), []byte(`{"schemaVersion":8,"name":"cli-ws"}`), 0o644); err != nil {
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
	untrustedJSON := `{"schemaVersion":8,"name":"live-ws","services":["nginx"],"watchers":[{"name":"evil","command":"echo pwned > ` + filepath.ToSlash(marker) + `"}]}`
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
	safeJSON := `{"schemaVersion":8,"name":"safe-ws","services":[]}`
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
	if err := os.WriteFile(manifestPath, []byte(`{"schemaVersion":8,"name":"tampered"}`), 0o644); err != nil {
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

func TestWorkspaceSwitchStopsPriorWatchersAndRefusesUntrustedWithoutDisruptingActive(t *testing.T) {
	a, _ := newTestApp(t)
	wsMod := testMod[*WorkspacesModule](t, a, "workspaces")
	svcMod := testMod[*ServicesModule](t, a, "services")

	sleepCmd := "sleep 30"
	if runtime.GOOS == "windows" {
		sleepCmd = "ping -n 30 127.0.0.1 >nul"
	}

	wsA := t.TempDir()
	wsB := t.TempDir()
	wsUntrusted := t.TempDir()

	manifestA := `{"schemaVersion":8,"name":"ws-a","watchers":[{"name":"dev","command":"` + sleepCmd + `"}]}`
	manifestB := `{"schemaVersion":8,"name":"ws-b","watchers":[{"name":"dev","command":"` + sleepCmd + `"}]}`
	manifestUntrusted := `{"schemaVersion":8,"name":"ws-evil","watchers":[{"name":"dev","command":"` + sleepCmd + `"}]}`

	if err := os.WriteFile(filepath.Join(wsA, config.WorkspaceManifestFilename), []byte(manifestA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsB, config.WorkspaceManifestFilename), []byte(manifestB), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsUntrusted, config.WorkspaceManifestFilename), []byte(manifestUntrusted), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := wsMod.api.TrustWorkspace(wsA); err != nil {
		t.Fatalf("TrustWorkspace(A): %v", err)
	}
	if _, err := wsMod.api.TrustWorkspace(wsB); err != nil {
		t.Fatalf("TrustWorkspace(B): %v", err)
	}

	resA, err := wsMod.api.WorkspaceSwitch(wsA)
	if err != nil {
		t.Fatalf("WorkspaceSwitch(A): %v", err)
	}
	if len(resA.WatchersStarted) != 1 {
		t.Fatalf("expected 1 watcher started for A, got %+v", resA)
	}
	watcherAID := resA.WatchersStarted[0]

	// Switching to an untrusted workspace MUST fail closed and keep A's watcher running.
	if _, err := wsMod.api.WorkspaceSwitch(wsUntrusted); err == nil {
		t.Fatal("expected WorkspaceSwitch to reject untrusted target")
	}
	active, _ := wsMod.api.ActiveWorkspace()
	if !sameWorkspacePath(active, wsA) {
		t.Fatalf("expected active workspace to remain A after failed switch, got %q", active)
	}
	foundARunning := false
	for _, w := range svcMod.ListWatchers() {
		if w.ID == watcherAID && w.Status == "running" {
			foundARunning = true
		}
	}
	if !foundARunning {
		t.Fatalf("expected A's watcher %q to stay running after failed switch", watcherAID)
	}

	// Switching to trusted B MUST stop A's watcher and start B's watcher.
	resB, err := wsMod.api.WorkspaceSwitch(wsB)
	if err != nil {
		t.Fatalf("WorkspaceSwitch(B): %v", err)
	}
	if len(resB.WatchersStopped) != 1 || resB.WatchersStopped[0] != watcherAID {
		t.Fatalf("expected A's watcher %q stopped on switch, got %+v", watcherAID, resB.WatchersStopped)
	}
	if len(resB.WatchersStarted) != 1 {
		t.Fatalf("expected B's watcher started, got %+v", resB)
	}
	for _, w := range svcMod.ListWatchers() {
		if w.ID == watcherAID && w.Status == "running" {
			t.Fatalf("expected A's watcher %q no longer running after switch to B", watcherAID)
		}
	}

	// Clean up B's watcher.
	if _, err := wsMod.api.WorkspaceDown(wsB); err != nil {
		t.Fatalf("WorkspaceDown(B): %v", err)
	}
}

func TestResolveWorkspaceRuntimesUsesRealScannedNodeVersion(t *testing.T) {
	prevScan := scanNodeVersions
	t.Cleanup(func() { scanNodeVersions = prevScan })

	tmp := t.TempDir()
	node20 := filepath.Join(tmp, "node20.exe")
	node22 := filepath.Join(tmp, "node22.exe")
	if err := os.WriteFile(node20, []byte("fake-node-20"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(node22, []byte("fake-node-22"), 0o644); err != nil {
		t.Fatal(err)
	}
	scanNodeVersions = func(_ string) []nodemgr.NodeVersion {
		return []nodemgr.NodeVersion{
			{Version: "22.11.0", NodeExe: node22, Active: true},
			{Version: "20.18.1", NodeExe: node20, Active: false},
		}
	}

	// Manifest requests "20" -> resolves to exact installed "20.18.1" + real binary SHA-256.
	rt := resolveWorkspaceRuntimes(Deps{}, &config.WorkspaceManifestV8{
		SchemaVersion: config.WorkspaceSchemaVersionV8,
		Runtimes:      config.WorkspaceRuntimes{Node: "20"},
	})
	if rt["node"].Version != "20.18.1" || rt["node"].Path != node20 || rt["node"].SHA256 == "" {
		t.Fatalf("expected resolved real Node 20.18.1 with SHA-256, got %+v", rt["node"])
	}

	// Manifest requests uninstalled "18" -> reports actual active installed "22.11.0" instead of faking "18".
	rtMismatch := resolveWorkspaceRuntimes(Deps{}, &config.WorkspaceManifestV8{
		SchemaVersion: config.WorkspaceSchemaVersionV8,
		Runtimes:      config.WorkspaceRuntimes{Node: "18"},
	})
	if rtMismatch["node"].Version != "22.11.0" || rtMismatch["node"].Path != node22 {
		t.Fatalf("expected active installed Node 22.11.0 rather than faked 18, got %+v", rtMismatch["node"])
	}
}

func TestWorkspaceUpStartsDeclaredPHPPool(t *testing.T) {
	a, _ := newTestApp(t)
	wsMod := testMod[*WorkspacesModule](t, a, "workspaces")
	svcMod := testMod[*ServicesModule](t, a, "services")
	t.Cleanup(func() {
		_ = svcMod.api.StopPHPPool("8.3")
	})

	// 1. Declared PHP version 8.3: starts the pool if installed on the host, or records a clear start error if absent.
	wsDir := t.TempDir()
	manifest := `{"schemaVersion":8,"name":"php-ws","runtimes":{"php":"8.3"}}`
	if err := os.WriteFile(filepath.Join(wsDir, config.WorkspaceManifestFilename), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wsMod.api.TrustWorkspace(wsDir); err != nil {
		t.Fatalf("TrustWorkspace: %v", err)
	}
	res, err := wsMod.api.WorkspaceUp(wsDir)
	if err != nil {
		t.Fatalf("WorkspaceUp: %v", err)
	}
	startedPool := false
	for _, s := range res.ServicesStarted {
		if strings.HasPrefix(s, "php:8.3") {
			startedPool = true
		}
	}
	erroredPool := false
	for _, e := range res.Errors {
		if strings.Contains(e, `start php pool "8.3"`) {
			erroredPool = true
		}
	}
	if !startedPool && !erroredPool {
		t.Fatalf("expected WorkspaceUp to start or attempt PHP pool 8.3, got res=%+v", res)
	}

	// 2. Non-existent PHP version deterministically records the start php pool attempt error.
	wsMissing := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsMissing, config.WorkspaceManifestFilename), []byte(`{"schemaVersion":8,"name":"php-missing","runtimes":{"php":"99.9"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wsMod.api.TrustWorkspace(wsMissing); err != nil {
		t.Fatalf("TrustWorkspace(missing): %v", err)
	}
	resMissing, err := wsMod.api.WorkspaceUp(wsMissing)
	if err != nil {
		t.Fatalf("WorkspaceUp(missing): %v", err)
	}
	foundMissingErr := false
	for _, e := range resMissing.Errors {
		if strings.Contains(e, `start php pool "99.9"`) {
			foundMissingErr = true
		}
	}
	if !foundMissingErr {
		t.Fatalf("expected WorkspaceUp to attempt starting PHP pool 99.9, got res=%+v", resMissing)
	}
}
