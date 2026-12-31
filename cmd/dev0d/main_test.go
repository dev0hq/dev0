package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

type fakeSecretStore struct {
	values map[string]string
	getErr error
}

func (f *fakeSecretStore) Set(k, v string) error {
	if f.values == nil {
		f.values = make(map[string]string)
	}
	f.values[k] = v
	return nil
}

func (f *fakeSecretStore) Get(k string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.values[k]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (f *fakeSecretStore) Delete(k string) error {
	delete(f.values, k)
	return nil
}

func buildDev0dBinary(t *testing.T) string {
	t.Helper()
	name := "dev0d"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	outPath := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", outPath, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build dev0d: %v\n%s", err, string(out))
	}
	return outPath
}

func testSocketEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-test-%d`, time.Now().UnixNano())
	}
	dir, err := os.MkdirTemp("", "d0-*")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	sock := filepath.Join(dir, "d.sock")
	if len(sock) > 95 {
		_ = os.RemoveAll(dir)
		dir, err = os.MkdirTemp("/tmp", "d0-*")
		if err != nil {
			t.Fatalf("mkdtemp /tmp: %v", err)
		}
		sock = filepath.Join(dir, "d.sock")
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return sock
}

func TestDev0dVersionAndFallbackVersion(t *testing.T) {
	if !strings.HasSuffix(version, "-dev") {
		t.Fatalf("expected fallback version ending in -dev, got %q", version)
	}
	bin := buildDev0dBinary(t)
	out, err := exec.Command(bin, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d -version failed: %v\n%s", err, string(out))
	}
	want := fmt.Sprintf("dev0d %s (ipc v%d)", version, daemon.ProtocolVersion)
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("unexpected -version output: got %q, want %q", strings.TrimSpace(string(out)), want)
	}
}

func TestDev0dTransportConfigFlags(t *testing.T) {
	bin := buildDev0dBinary(t)

	// Valid custom endpoint prints cleanly with -print-endpoint.
	ep := testSocketEndpoint(t)
	out, err := exec.Command(bin, "-socket", ep, "-print-endpoint").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d -print-endpoint failed: %v\n%s", err, string(out))
	}
	if strings.TrimSpace(string(out)) != ep {
		t.Fatalf("unexpected endpoint output: got %q, want %q", strings.TrimSpace(string(out)), ep)
	}

	// Default endpoint matches daemon.DefaultEndpoint().
	wantDefault, err := daemon.DefaultEndpoint()
	if err != nil {
		t.Fatalf("daemon.DefaultEndpoint: %v", err)
	}
	defOut, err := exec.Command(bin, "-print-endpoint").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d default -print-endpoint failed: %v\n%s", err, string(defOut))
	}
	if strings.TrimSpace(string(defOut)) != wantDefault {
		t.Fatalf("default endpoint mismatch: got %q, want %q", strings.TrimSpace(string(defOut)), wantDefault)
	}

	// Invalid TCP-style socket endpoint must be rejected.
	if badOut, err := exec.Command(bin, "-socket", "tcp://127.0.0.1:9999", "-print-endpoint").CombinedOutput(); err == nil {
		t.Fatalf("expected invalid TCP socket endpoint to fail, got output: %s", string(badOut))
	}
}

func TestDev0dGracefulShutdownViaIPC(t *testing.T) {
	bin := buildDev0dBinary(t)
	ep := testSocketEndpoint(t)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "-no-services", "-socket", ep)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dev0d: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	client := daemon.NewClient(ep, 2*time.Second)
	var ready bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		pingCtx, pingCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		err := client.Ping(pingCtx)
		pingCancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		cancel()
		<-done //nolint:errcheck
		t.Fatalf("dev0d did not respond to ping on %s in time", ep)
	}

	st, err := client.Status(ctx)
	if err != nil {
		cancel()
		<-done //nolint:errcheck
		t.Fatalf("client.Status failed: %v", err)
	}
	if st.Version != version {
		cancel()
		<-done //nolint:errcheck
		t.Fatalf("expected status version %s, got %q", version, st.Version)
	}

	if err := client.Shutdown(ctx); err != nil {
		cancel()
		<-done //nolint:errcheck
		t.Fatalf("client.Shutdown RPC failed: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("dev0d exited with error after graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		cancel()
		<-done //nolint:errcheck
		t.Fatal("dev0d did not exit gracefully within 5s after daemon.shutdown RPC")
	}
}

func TestDev0dSSHHostLookupAuthLockedAndNoLeak(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "dev0.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	host := store.SSHHost{
		ID:        "ssh-lock-1",
		Label:     "Locked Host",
		Host:      "127.0.0.1",
		Port:      22,
		Username:  "dev",
		AuthType:  "password",
		SecretRef: "sec_ssh_lock",
		Env:       "local",
	}
	if err := st.SaveSSHHost(host); err != nil {
		t.Fatalf("SaveSSHHost: %v", err)
	}

	locked := &fakeSecretStore{getErr: errors.New("keyring locked")}
	lookup := newSSHHostLookup(st, locked)
	if _, _, err := lookup(host.ID); !errors.Is(err, daemon.ErrTunnelAuthLocked) {
		t.Fatalf("expected ErrTunnelAuthLocked on locked keyring, got %v", err)
	}

	missing := &fakeSecretStore{}
	lookupMissing := newSSHHostLookup(st, missing)
	if _, _, err := lookupMissing(host.ID); !errors.Is(err, daemon.ErrTunnelAuthLocked) {
		t.Fatalf("expected ErrTunnelAuthLocked on missing password credential, got %v", err)
	}

	unlocked := &fakeSecretStore{values: map[string]string{"sec_ssh_lock": "super-secret-pw"}}
	lookupOK := newSSHHostLookup(st, unlocked)
	gotHost, gotSecret, err := lookupOK(host.ID)
	if err != nil || gotHost.ID != host.ID || gotSecret != "super-secret-pw" {
		t.Fatalf("expected unlocked lookup success, got host=%+v secret=%q err=%v", gotHost, gotSecret, err)
	}
}

func TestDev0dBackupScheduleSyncAndTrigger(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	targetSQLite := filepath.Join(tmp, "app.sqlite")
	if err := os.WriteFile(targetSQLite, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	conn := store.DBConnection{
		ID:       "conn-1",
		Label:    "App SQLite",
		Engine:   "sqlite",
		FilePath: targetSQLite,
		Env:      "local",
	}
	if err := st.SaveDBConnection(conn); err != nil {
		t.Fatalf("SaveDBConnection: %v", err)
	}
	backupDir := filepath.Join(tmp, "backups")
	sched := store.DBBackupSchedule{
		ID:            "bsched-1",
		ConnectionID:  conn.ID,
		Label:         "Nightly",
		Cron:          "@daily",
		BackupDir:     backupDir,
		Retention:     3,
		PassphraseRef: "bakpass_1",
		Enabled:       true,
	}
	if err := st.SaveDBBackupSchedule(sched); err != nil {
		t.Fatalf("SaveDBBackupSchedule: %v", err)
	}

	secrets := &fakeSecretStore{values: map[string]string{"bakpass_1": "correct-horse-battery"}}
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)

	owner := daemon.NewSchedulerOwner(true, newBackupJobTrigger(st, sqlMgr, secrets, nil))
	synced := syncBackupScheduleJobs(owner, st)
	if len(synced) != 1 {
		t.Fatalf("expected 1 synced schedule, got %d", len(synced))
	}
	jobs := owner.List()
	if len(jobs) != 1 || jobs[0].ID != "bsched-1" || jobs[0].Kind != "backup" {
		t.Fatalf("unexpected jobs in SchedulerOwner: %+v", jobs)
	}

	entry, err := owner.Trigger(context.Background(), "bsched-1", "test")
	if err != nil || entry.Status != "ok" {
		t.Fatalf("owner.Trigger failed: entry=%+v err=%v", entry, err)
	}
	updated, ok, err := st.GetDBBackupSchedule("bsched-1")
	if err != nil || !ok || updated.LastStatus != "ok" || updated.LastBackup == "" {
		t.Fatalf("expected persisted schedule run status ok, got %+v ok=%v err=%v", updated, ok, err)
	}
	if _, err := os.Stat(filepath.Join(backupDir, updated.LastBackup)); err != nil {
		t.Fatalf("expected encrypted backup file written: %v", err)
	}

	if err := st.DeleteDBBackupSchedule("bsched-1"); err != nil {
		t.Fatalf("DeleteDBBackupSchedule: %v", err)
	}
	syncBackupScheduleJobs(owner, st)
	if len(owner.List()) != 0 {
		t.Fatalf("expected removed schedule pruned from SchedulerOwner, got %+v", owner.List())
	}
}

func TestLoadDaemonProxyRoutesStaticPHPPortZero(t *testing.T) {
	base := t.TempDir()
	wwwRoot := filepath.Join(base, "www")
	staticDir := filepath.Join(wwwRoot, "landing")
	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{
		BaseDir:     base,
		RuntimesDir: filepath.Join(base, "runtimes"),
		CertsDir:    filepath.Join(base, "certs"),
	}
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	routes := loadDaemonProxyRoutes(paths, cfg, nil)
	if len(routes) != 1 || routes[0].Runtime != "static" || routes[0].PHPPort != 0 {
		t.Fatalf("expected static daemon route with PHPPort=0, got %+v", routes)
	}
}

func TestDev0dHostParityHelpers(t *testing.T) {
	// 1. Vault env resolver prefers per-service secret, falls back to shared vault secret.
	secrets := &fakeSecretStore{values: map[string]string{
		"dev0/service/api/DB_PASS": "svc-secret",
		"dev0/vault/DB_PASS":       "vault-fallback",
		"dev0/vault/SHARED_KEY":    "shared-secret",
	}}
	resolver := newVaultEnvResolver(secrets)
	resolved := resolver("api", []string{"DB_PASS", "SHARED_KEY", "MISSING"})
	if resolved["DB_PASS"] != "svc-secret" || resolved["SHARED_KEY"] != "shared-secret" || len(resolved) != 2 {
		t.Fatalf("unexpected vault env resolution: %+v", resolved)
	}

	// 2. SSH ProxyCommand lookup gracefully handles missing table and returns configured row.
	st, err := store.Open(filepath.Join(t.TempDir(), "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	pcLookup := newSSHProxyCommandLookup(st)
	if pc, err := pcLookup("h1"); err != nil || pc.Command != "" {
		t.Fatalf("expected empty ProxyCommand on missing table, got pc=%+v err=%v", pc, err)
	}
	if _, err := st.SQL().Exec(`CREATE TABLE ssh_host_options (host_id TEXT PRIMARY KEY, proxy_command TEXT, proxy_command_sha256 TEXT, key_type TEXT, updated_at TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQL().Exec(`INSERT INTO ssh_host_options VALUES ('h1', 'cloudflared access ssh', 'abc123', '', '')`); err != nil {
		t.Fatal(err)
	}
	pc, err := pcLookup("h1")
	if err != nil || pc.Command != "cloudflared access ssh" || pc.SHA256 != "abc123" {
		t.Fatalf("unexpected ProxyCommand lookup: pc=%+v err=%v", pc, err)
	}

	// 3. loadDaemonProxyRoutes merges persisted SQLite site aliases.
	if _, err := st.SQL().Exec(`ALTER TABLE sites ADD COLUMN aliases_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	wwwRoot := filepath.Join(base, "www")
	siteDir := filepath.Join(wwwRoot, "shop")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{
		BaseDir:     base,
		RuntimesDir: filepath.Join(base, "runtimes"),
		CertsDir:    filepath.Join(base, "certs"),
	}
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	discovered := vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, paths.CertsDir)
	if len(discovered) != 1 {
		t.Fatalf("expected 1 discovered site, got %+v", discovered)
	}
	if _, err := st.SQL().Exec(`INSERT INTO sites (id, domain, path, runtime, proxy_port, tls_enabled, created_at, aliases_json) VALUES (?, ?, ?, ?, 0, 0, ?, ?)`,
		discovered[0].ID, "shop.test", siteDir, "static", "2026-12-26T00:00:00Z", `["api.shop.test","admin.shop.test"]`); err != nil {
		t.Fatal(err)
	}
	withAliases := loadDaemonProxyRoutes(paths, cfg, st)
	if len(withAliases) != 1 || len(withAliases[0].Aliases) != 2 || withAliases[0].Aliases[0] != "api.shop.test" {
		t.Fatalf("expected persisted SQLite aliases merged into route, got %+v", withAliases)
	}
}

func TestDev0dIPCv9HandlersRegistered(t *testing.T) {
	bin := buildDev0dBinary(t)
	ep := testSocketEndpoint(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "-no-services", "-socket", ep)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dev0d: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer func() {
		cancel()
		<-done //nolint:errcheck
	}()

	client := daemon.NewClient(ep, 2*time.Second)
	deadline := time.Now().Add(5 * time.Second)
	var ready bool
	for time.Now().Before(deadline) {
		pCtx, pCancel := context.WithTimeout(ctx, 500*time.Millisecond)
		err := client.Ping(pCtx)
		pCancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("dev0d did not respond to ping on %s", ep)
	}

	var v9 daemon.IPCv9Status
	var callErr error
	for range 10 {
		if callErr = client.Call(ctx, "ipc.v9.status", nil, &v9); callErr == nil {
			break
		}
		if !strings.Contains(strings.ToLower(callErr.Error()), "cannot find the file") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if callErr != nil {
		t.Fatalf("ipc.v9.status failed: %v", callErr)
	}
	if v9.ProtocolVersion != daemon.ProtocolVersion || !v9.MandatoryStreamCredits || !v9.LegacyMCPEventsRetired {
		t.Fatalf("unexpected ipc.v9.status: %+v", v9)
	}

	var hubV5 daemon.MCPHubV5Status
	for range 10 {
		if callErr = client.Call(ctx, "mcp.hub.v5.status", nil, &hubV5); callErr == nil {
			break
		}
		if !strings.Contains(strings.ToLower(callErr.Error()), "cannot find the file") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if callErr != nil {
		t.Fatalf("mcp.hub.v5.status failed: %v", callErr)
	}
	if !hubV5.LegacyEventsRetired || len(hubV5.SupportedProtocolVersions) == 0 {
		t.Fatalf("unexpected mcp.hub.v5.status: %+v", hubV5)
	}
	_ = client.Shutdown(ctx)
}

func TestDev0dOwnershipGatesAndReload(t *testing.T) {
	srv := daemon.NewServer(daemon.ServerConfig{Version: "10.0.0-test"})
	broker := daemon.NewDBPoolBroker()
	dataPlane := daemon.NewDataPlaneBroker(broker, false)
	proxyOwner := daemon.NewProxyOwner(false, nil)
	tunnelOwner := daemon.NewTunnelOwner(false, nil)
	schedOwner := daemon.NewSchedulerOwner(false, nil)
	ptyMux := daemon.NewPTYMux(nil, srv)
	defer ptyMux.CloseAll()
	mcpWiring, err := wireDaemonMCPFromRuntime(srv, false, "10.0.0-test", config.Config{}, &daemonRuntimeHost{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mcpWiring.Close() }()

	targets := &daemonOwnershipTargets{
		proxyOwner:  proxyOwner,
		tunnelOwner: tunnelOwner,
		schedOwner:  schedOwner,
		ptyMux:      ptyMux,
		dataPlane:   dataPlane,
		mcpWiring:   mcpWiring,
	}

	// Enabled=false must gate ALL owners off even when every Own* flag is true.
	disabledCfg := config.Config{
		Daemon: config.DaemonConfig{
			Enabled:      false,
			OwnProxy:     true,
			OwnTunnels:   true,
			OwnScheduler: true,
			OwnPTY:       true,
			OwnMCP:       true,
			OwnDataPlane: true,
		},
	}
	res := targets.reload(context.Background(), disabledCfg, nil)
	if proxyOwner.IsOwned() || tunnelOwner.IsOwned() || schedOwner.IsOwned() || ptyMux.IsEnabled() || dataPlane.IsOwned() || mcpWiring.Hub.Status().Owned || mcpWiring.Hub.Status().Running {
		t.Fatalf("expected all owners gated off when daemon.Enabled=false, res=%+v", res)
	}
	for _, k := range []string{"ownProxy", "ownTunnels", "ownScheduler", "ownPty", "ownMcp", "ownDataPlane"} {
		if res[k] != false {
			t.Fatalf("expected reload response %s=false when disabled, got %v", k, res[k])
		}
	}

	// Flipping Enabled=true + OwnPTY=true + OwnMCP=true must enable ptyMux and auto-start MCPHub with a token.
	enabledCfg := disabledCfg
	enabledCfg.Daemon.Enabled = true
	res = targets.reload(context.Background(), enabledCfg, nil)
	if !proxyOwner.IsOwned() || !tunnelOwner.IsOwned() || !schedOwner.IsOwned() || !ptyMux.IsEnabled() || !dataPlane.IsOwned() || !mcpWiring.Hub.Status().Running {
		t.Fatalf("expected all owners enabled and MCPHub started on reload, res=%+v hub=%+v", res, mcpWiring.Hub.Status())
	}
	if mcpWiring.Token() == "" {
		t.Fatal("expected non-empty MCP bearer token after reload flipped ownMCP false -> true")
	}

	// Flipping OwnPTY=false and OwnMCP=false must disable ptyMux, stop MCPHub, and wipe the token.
	enabledCfg.Daemon.OwnPTY = false
	enabledCfg.Daemon.OwnMCP = false
	targets.reload(context.Background(), enabledCfg, nil)
	if ptyMux.IsEnabled() || mcpWiring.Hub.Status().Running || mcpWiring.Token() != "" {
		t.Fatalf("expected ptyMux disabled and MCPHub stopped/token cleared on reload, pty=%v hub=%+v tokLen=%d", ptyMux.IsEnabled(), mcpWiring.Hub.Status(), len(mcpWiring.Token()))
	}

	// Re-enable OwnMCP, then flip Daemon.Enabled=false: running MCPHub must stop and clear token.
	enabledCfg.Daemon.OwnMCP = true
	targets.reload(context.Background(), enabledCfg, nil)
	if !mcpWiring.Hub.Status().Running || mcpWiring.Token() == "" {
		t.Fatalf("expected MCPHub running again with token, hub=%+v tokLen=%d", mcpWiring.Hub.Status(), len(mcpWiring.Token()))
	}
	enabledCfg.Daemon.Enabled = false
	res = targets.reload(context.Background(), enabledCfg, nil)
	if mcpWiring.Hub.Status().Running || mcpWiring.Hub.Status().Owned || mcpWiring.Token() != "" || res["ownMcp"] != false {
		t.Fatalf("expected MCPHub stopped and token cleared when daemon.Enabled=false, hub=%+v tokLen=%d res=%+v", mcpWiring.Hub.Status(), len(mcpWiring.Token()), res)
	}
}
