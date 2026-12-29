package app

import (
	"errors"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

func newTestRemotesModule(t *testing.T, runner RemoteCommandRunner) (*RemotesModule, *store.DB) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "remotes.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	mod := NewRemotesModule()
	if err := db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{DB: db}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	mod.runner = runner
	return mod, db
}

func TestRemotesModuleManifestAndMigration(t *testing.T) {
	mod, db := newTestRemotesModule(t, nil)
	mf := mod.Manifest()
	if mf.ID != "remotes" || mf.Label != "Remotes" || mf.Order != 16 || !mf.DefaultEnabled {
		t.Fatalf("unexpected RemotesModule manifest: %+v", mf)
	}

	var name string
	if err := db.SQL().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='trusted_remotes'`).Scan(&name); err != nil {
		t.Fatalf("expected trusted_remotes table after migration: %v", err)
	}
	if err := db.SQL().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='remote_devboxes'`).Scan(&name); err != nil {
		t.Fatalf("expected remote_devboxes table after migration: %v", err)
	}
}

func TestRemotesFailClosedTrustAndProdGuard(t *testing.T) {
	var calls []string
	runner := func(hostID, command string) (ssh.CommandResult, error) {
		calls = append(calls, hostID+":"+command)
		if strings.Contains(command, "list-units") {
			return ssh.CommandResult{
				HostID:   hostID,
				Command:  command,
				Output:   "nginx.service loaded active running Nginx HTTP server\n",
				ExitCode: 0,
			}, nil
		}
		if strings.Contains(command, "journalctl") {
			return ssh.CommandResult{
				HostID:   hostID,
				Command:  command,
				Output:   "2026-12-21T12:00:00Z started\n2026-12-21T12:00:01Z token=ghp_123456789012345678901234\n",
				ExitCode: 0,
			}, nil
		}
		return ssh.CommandResult{HostID: hostID, Command: command, Output: "ok password=supersecret", ExitCode: 0}, nil
	}

	mod, _ := newTestRemotesModule(t, runner)

	box := remote.Devbox{
		ID:         "api-prod",
		Name:       "API Prod",
		Host:       "api.prod.internal",
		Port:       22,
		User:       "deploy",
		Env:        "production",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_prod1",
		Services:   []string{"nginx.service"},
		Tunnels:    []remote.TunnelSpec{{Name: "http", LocalPort: 8080, RemotePort: 80}},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote: %v", err)
	}

	list, err := mod.api.ListRemotes()
	if err != nil || len(list) != 1 || list[0].ID != "api-prod" {
		t.Fatalf("unexpected ListRemotes: list=%+v err=%v", list, err)
	}

	// Untrusted -> status, service control, and logs MUST fail closed without running SSH.
	if _, err := mod.api.CheckRemoteStatus(box.ID); err == nil {
		t.Fatal("expected CheckRemoteStatus to reject untrusted devbox")
	}
	if _, err := mod.api.ControlRemoteService(box.ID, "nginx.service", "restart", true); err == nil {
		t.Fatal("expected ControlRemoteService to reject untrusted devbox even with confirmProd=true")
	}
	if _, err := mod.api.GetRemoteLogs(box.ID, "nginx.service", 50); err == nil {
		t.Fatal("expected GetRemoteLogs to reject untrusted devbox")
	}
	if len(calls) != 0 {
		t.Fatalf("SSH runner must not be invoked for untrusted devbox, got %v", calls)
	}

	// Trust devbox.
	rec, err := mod.api.TrustRemote(box.ID)
	if err != nil || rec.SpecSHA256 == "" {
		t.Fatalf("TrustRemote failed: rec=%+v err=%v", rec, err)
	}

	// CheckRemoteStatus now succeeds and parses services.
	st, err := mod.api.CheckRemoteStatus(box.ID)
	if err != nil || !st.Trust.Trusted || len(st.Services) != 1 || st.Services[0].State != "running" {
		t.Fatalf("unexpected CheckRemoteStatus: %+v err=%v", st, err)
	}

	// Production env MUST block ControlRemoteService without confirmProd=true.
	if _, err := mod.api.ControlRemoteService(box.ID, "nginx.service", "restart", false); err == nil {
		t.Fatal("expected ControlRemoteService to block production without confirmProd")
	}

	// Undeclared service and injection attempts MUST be rejected.
	if _, err := mod.api.ControlRemoteService(box.ID, "ssh.service", "restart", true); err == nil {
		t.Fatal("expected undeclared service to be rejected")
	}
	if _, err := mod.api.ControlRemoteService(box.ID, "nginx.service;id", "restart", true); err == nil {
		t.Fatal("expected injected service name to be rejected")
	}

	// Confirmed prod service control runs and redacts output.
	actRes, err := mod.api.ControlRemoteService(box.ID, "nginx.service", "restart", true)
	if err != nil {
		t.Fatalf("ControlRemoteService confirmed prod: %v", err)
	}
	if strings.Contains(actRes.Output, "supersecret") {
		t.Fatalf("expected secret in action output to be redacted, got %q", actRes.Output)
	}

	// Logs are fetched and redacted via store.Redact.
	logRes, err := mod.api.GetRemoteLogs(box.ID, "nginx.service", 10)
	if err != nil {
		t.Fatalf("GetRemoteLogs: %v", err)
	}
	if len(logRes.Lines) != 2 || strings.Contains(logRes.Lines[1], "ghp_") {
		t.Fatalf("expected redacted log lines, got %+v", logRes.Lines)
	}

	// ValidateRemoteTunnels enforces confirmProd for production.
	tunRes, err := mod.api.ValidateRemoteTunnels(box.ID, false)
	if err != nil || tunRes.Valid || !tunRes.RequiresProdConfirm {
		t.Fatalf("expected tunnel validation prod guard, got %+v err=%v", tunRes, err)
	}
	tunRes, err = mod.api.ValidateRemoteTunnels(box.ID, true)
	if err != nil || !tunRes.Valid {
		t.Fatalf("expected confirmed tunnel validation to pass, got %+v err=%v", tunRes, err)
	}

	// Modifying spec invalidates trust (fail-closed).
	box.Port = 2222
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote drift: %v", err)
	}
	prevCalls := len(calls)
	if _, err := mod.api.ControlRemoteService(box.ID, "nginx.service", "restart", true); err == nil {
		t.Fatal("expected drifted devbox to fail closed")
	}
	if len(calls) != prevCalls {
		t.Fatal("SSH runner must not execute after spec drift")
	}

	// DeleteRemote cleans up box and trust record.
	if err := mod.api.DeleteRemote(box.ID); err != nil {
		t.Fatalf("DeleteRemote: %v", err)
	}
	list, err = mod.api.ListRemotes()
	if err != nil || len(list) != 0 {
		t.Fatalf("expected empty list after delete, got %+v err=%v", list, err)
	}
}

func TestRemotesCLIAndDisabledModule(t *testing.T) {
	runner := func(hostID, command string) (ssh.CommandResult, error) {
		return ssh.CommandResult{HostID: hostID, Command: command, Output: "nginx.service loaded active running Nginx\n", ExitCode: 0}, nil
	}
	mod, _ := newTestRemotesModule(t, runner)

	box := remote.Devbox{
		ID:         "dev-cli",
		Name:       "Dev CLI",
		Host:       "dev.internal",
		Port:       22,
		User:       "dev",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_dev1",
		Services:   []string{"nginx.service"},
		Tunnels:    []remote.TunnelSpec{{LocalPort: 8080, RemotePort: 80}},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote: %v", err)
	}

	cmds := mod.CLICommands()
	if len(cmds) != 1 || cmds[0].Name != "remote" {
		t.Fatalf("unexpected CLI commands: %+v", cmds)
	}
	run := cmds[0].Run

	for _, tc := range [][]string{
		{"list"},
		{"trust", box.ID},
		{"status", box.ID},
		{"service", box.ID, "nginx.service", "status"},
		{"tunnels", box.ID},
		{"revoke", box.ID},
	} {
		if _, err := run(tc); err != nil {
			t.Errorf("CLI remote %v failed: %v", tc, err)
		}
	}
	if _, err := run([]string{"status", box.ID}); err == nil {
		t.Error("expected status after revoke to fail closed")
	}
	if _, err := run(nil); err == nil {
		t.Error("expected error for missing subcommand")
	}
	if _, err := run([]string{"bogus"}); err == nil {
		t.Error("expected error for unknown subcommand")
	}

	if err := mod.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.ListRemotes(); !errors.Is(err, ErrModuleDisabled) {
		t.Fatalf("expected ErrModuleDisabled after Close, got %v", err)
	}
}

type fakeRemoteTunnelCtrl struct {
	active   map[string]ssh.TunnelStatus
	failPort int
	startLog []string
	stopLog  []string
	metaLog  []RemoteTunnelMeta
}

func newFakeRemoteTunnelCtrl() *fakeRemoteTunnelCtrl {
	return &fakeRemoteTunnelCtrl{active: make(map[string]ssh.TunnelStatus)}
}

func (f *fakeRemoteTunnelCtrl) StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	return f.StartTunnelWithMeta(id, hostID, localPort, remoteAddr, RemoteTunnelMeta{Kind: "local"})
}

func (f *fakeRemoteTunnelCtrl) StartTunnelWithMeta(id, hostID string, localPort int, remoteAddr string, meta RemoteTunnelMeta) (ssh.TunnelStatus, error) {
	f.startLog = append(f.startLog, id)
	f.metaLog = append(f.metaLog, meta)
	if f.failPort > 0 && localPort == f.failPort {
		return ssh.TunnelStatus{}, errors.New("bind failed")
	}
	kind := meta.Kind
	if kind == "" {
		kind = "local"
	}
	st := ssh.TunnelStatus{
		ID:         id,
		HostID:     hostID,
		Kind:       kind,
		LocalAddr:  "127.0.0.1:" + strconv.Itoa(localPort),
		RemoteAddr: remoteAddr,
		Active:     true,
	}
	f.active[id] = st
	return st, nil
}

func (f *fakeRemoteTunnelCtrl) StopTunnel(id string) error {
	f.stopLog = append(f.stopLog, id)
	delete(f.active, id)
	return nil
}

func (f *fakeRemoteTunnelCtrl) ListTunnels() []ssh.TunnelStatus {
	out := make([]ssh.TunnelStatus, 0, len(f.active))
	for _, st := range f.active {
		out = append(out, st)
	}
	return out
}

func TestRemotesTunnelsLifecycleTrustAndRollback(t *testing.T) {
	mod, _ := newTestRemotesModule(t, nil)
	ctrl := newFakeRemoteTunnelCtrl()
	mod.tunnelCtrl = ctrl

	box := remote.Devbox{
		ID:         "prod-box",
		Name:       "Prod Box",
		Host:       "prod.internal",
		Port:       22,
		User:       "deploy",
		Env:        "production",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_prod",
		Services:   []string{"api.service"},
		Tunnels: []remote.TunnelSpec{
			{Name: "pg", BindAddr: "127.0.0.1", LocalPort: 15432, RemoteHost: "127.0.0.1", RemotePort: 5432},
			{Name: "redis", BindAddr: "127.0.0.1", LocalPort: 16379, RemoteHost: "127.0.0.1", RemotePort: 6379},
		},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote: %v", err)
	}

	// ListRemotesWithTrust reports untrusted immediately before TrustRemote.
	summary, err := mod.api.ListRemotesWithTrust()
	if err != nil || len(summary) != 1 || summary[0].Trust.Trusted {
		t.Fatalf("expected untrusted summary on load, got %+v err=%v", summary, err)
	}

	// Fail closed when untrusted.
	if _, err := mod.api.StartRemoteTunnels(box.ID, true); err == nil {
		t.Fatal("expected StartRemoteTunnels to reject untrusted devbox")
	}
	if len(ctrl.startLog) != 0 {
		t.Fatalf("no tunnel should start when untrusted, got %v", ctrl.startLog)
	}

	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatalf("TrustRemote: %v", err)
	}

	// ListRemotesWithTrust reports trusted immediately.
	summary, err = mod.api.ListRemotesWithTrust()
	if err != nil || len(summary) != 1 || !summary[0].Trust.Trusted || summary[0].Trust.CurrentSHA256 == "" {
		t.Fatalf("expected trusted summary after TrustRemote, got %+v err=%v", summary, err)
	}

	// Fail closed on production without confirmProd.
	if _, err := mod.api.StartRemoteTunnels(box.ID, false); err == nil {
		t.Fatal("expected StartRemoteTunnels to block production without confirmProd")
	}

	// Partial failure rolls back already-started tunnels.
	ctrl.failPort = 16379
	if _, err := mod.api.StartRemoteTunnels(box.ID, true); err == nil {
		t.Fatal("expected partial start failure to return error")
	}
	if len(ctrl.ListTunnels()) != 0 {
		t.Fatalf("expected rollback to stop first tunnel on partial failure, active=%+v", ctrl.ListTunnels())
	}
	ctrl.failPort = 0

	// CLI `remote tunnels up` with --confirm-prod starts both tunnels.
	run := mod.CLICommands()[0].Run
	if _, err := run([]string{"tunnels", "up", box.ID, "--confirm-prod"}); err != nil {
		t.Fatalf("CLI remote tunnels up failed: %v", err)
	}
	summary, err = mod.api.ListRemotesWithTrust()
	if err != nil || len(summary[0].ActiveTunnels) != 2 {
		t.Fatalf("expected 2 active tunnels in ListRemotesWithTrust, got %+v err=%v", summary, err)
	}

	// CLI `remote tunnels down` stops both tunnels.
	if _, err := run([]string{"tunnels", "down", box.ID}); err != nil {
		t.Fatalf("CLI remote tunnels down failed: %v", err)
	}
	if len(ctrl.ListTunnels()) != 0 {
		t.Fatalf("expected 0 active tunnels after down, got %+v", ctrl.ListTunnels())
	}
}

func TestRemoteTunnelIDDotFormatAndMetaForwarding(t *testing.T) {
	validRe := regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	tid := remoteTunnelID("prod-box", 15432)
	if tid != "remote.prod-box.15432" || !validRe.MatchString(tid) {
		t.Fatalf("expected dot-separated daemon-valid tunnel ID, got %q", tid)
	}
	if remoteTunnelPrefix("prod-box") != "remote.prod-box." {
		t.Fatalf("unexpected prefix %q", remoteTunnelPrefix("prod-box"))
	}

	mod, _ := newTestRemotesModule(t, nil)
	ctrl := newFakeRemoteTunnelCtrl()
	mod.tunnelCtrl = ctrl
	box := remote.Devbox{
		ID:         "meta-box",
		Name:       "Meta Box",
		Host:       "meta.internal",
		Port:       22,
		User:       "deploy",
		Env:        "production",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_meta",
		Tunnels: []remote.TunnelSpec{
			{Name: "socks", Kind: "socks", BindAddr: "127.0.0.1", LocalPort: 1080, RemoteHost: "127.0.0.1", RemotePort: 1080},
		},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.StartRemoteTunnels(box.ID, true); err != nil {
		t.Fatalf("StartRemoteTunnels: %v", err)
	}
	if len(ctrl.startLog) != 1 || ctrl.startLog[0] != "remote.meta-box.1080" {
		t.Fatalf("unexpected startLog: %v", ctrl.startLog)
	}
	if len(ctrl.metaLog) != 1 || ctrl.metaLog[0].Kind != "socks" || ctrl.metaLog[0].Env != "production" || !ctrl.metaLog[0].ConfirmProd {
		t.Fatalf("expected forwarded kind/env/confirmProd, got %+v", ctrl.metaLog)
	}

	// Verify -R tunnels produce distinct dot-separated daemon-valid IDs keyed by RemotePort.
	r1 := remoteTunnelIDForSpec("app-box", remote.TunnelSpec{Kind: "remote", LocalPort: 3000, RemotePort: 8081})
	r2 := remoteTunnelIDForSpec("app-box", remote.TunnelSpec{Kind: "remote", LocalPort: 3000, RemotePort: 8082})
	l1 := remoteTunnelIDForSpec("app-box", remote.TunnelSpec{Kind: "local", LocalPort: 3000, RemotePort: 5432})
	if r1 != "remote.app-box.r.8081" || r2 != "remote.app-box.r.8082" || l1 != "remote.app-box.3000" {
		t.Fatalf("unexpected tunnel IDs: r1=%q r2=%q l1=%q", r1, r2, l1)
	}
	for _, id := range []string{r1, r2, l1} {
		if !validRe.MatchString(id) || !strings.HasPrefix(id, remoteTunnelPrefix("app-box")) {
			t.Fatalf("tunnel ID %q failed format/prefix check", id)
		}
	}
}
