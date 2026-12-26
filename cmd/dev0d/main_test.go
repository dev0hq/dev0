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
	return filepath.Join(t.TempDir(), "dev0d.sock")
}

func TestDev0dVersionAndFallbackVersion(t *testing.T) {
	if version != "8.0.0-dev" {
		t.Fatalf("expected fallback version 8.0.0-dev, got %q", version)
	}
	bin := buildDev0dBinary(t)
	out, err := exec.Command(bin, "-version").CombinedOutput()
	if err != nil {
		t.Fatalf("dev0d -version failed: %v\n%s", err, string(out))
	}
	want := fmt.Sprintf("dev0d 8.0.0-dev (ipc v%d)", daemon.ProtocolVersion)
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
		<-done
		t.Fatalf("dev0d did not respond to ping on %s in time", ep)
	}

	st, err := client.Status(ctx)
	if err != nil {
		cancel()
		<-done
		t.Fatalf("client.Status failed: %v", err)
	}
	if st.Version != "8.0.0-dev" {
		cancel()
		<-done
		t.Fatalf("expected status version 8.0.0-dev, got %q", st.Version)
	}

	if err := client.Shutdown(ctx); err != nil {
		cancel()
		<-done
		t.Fatalf("client.Shutdown RPC failed: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("dev0d exited with error after graceful shutdown: %v", err)
		}
	case <-time.After(5 * time.Second):
		cancel()
		<-done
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
	routes := loadDaemonProxyRoutes(paths, cfg)
	if len(routes) != 1 || routes[0].Runtime != "static" || routes[0].PHPPort != 0 {
		t.Fatalf("expected static daemon route with PHPPort=0, got %+v", routes)
	}
}
