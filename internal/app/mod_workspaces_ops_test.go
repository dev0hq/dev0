package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

type stubRemoteTunnelCtrl struct {
	started []string
	stopped []string
}

func (c *stubRemoteTunnelCtrl) StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	c.started = append(c.started, id)
	return ssh.TunnelStatus{ID: id, HostID: hostID, LocalAddr: "127.0.0.1", RemoteAddr: remoteAddr, Active: true}, nil
}

func (c *stubRemoteTunnelCtrl) StopTunnel(id string) error {
	c.stopped = append(c.stopped, id)
	return nil
}

func (c *stubRemoteTunnelCtrl) ListTunnels() []ssh.TunnelStatus {
	out := make([]ssh.TunnelStatus, 0, len(c.started))
	for _, id := range c.started {
		out = append(out, ssh.TunnelStatus{ID: id, Active: true})
	}
	return out
}

func TestWorkspacesBootstrapPortableLockProxyAndRemoteGuard(t *testing.T) {
	baseDir := t.TempDir()
	db, err := store.Open(filepath.Join(baseDir, "test.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	wsMod := NewWorkspacesModule()
	remMod := NewRemotesModule()
	if err := db.ApplyModuleMigrations(wsMod.Manifest().ID, wsMod.Migrations()); err != nil {
		t.Fatalf("ws migrations: %v", err)
	}
	if err := db.ApplyModuleMigrations(remMod.Manifest().ID, remMod.Migrations()); err != nil {
		t.Fatalf("rem migrations: %v", err)
	}

	paths := config.Paths{BaseDir: baseDir}
	savedCfg := config.Defaults(paths)
	deps := Deps{
		DB:    db,
		Paths: paths,
		Config: func() config.Config {
			return savedCfg
		},
		SaveConfig: func(next config.Config) (config.Config, error) {
			savedCfg = next
			return savedCfg, nil
		},
	}
	host := NewModuleHost(deps)
	_ = host.Register(wsMod)
	_ = host.Register(remMod)
	deps.Host = host
	if err := wsMod.Init(deps); err != nil {
		t.Fatalf("ws Init: %v", err)
	}
	if err := remMod.Init(deps); err != nil {
		t.Fatalf("rem Init: %v", err)
	}
	ctrl := &stubRemoteTunnelCtrl{}
	remMod.tunnelCtrl = ctrl

	// Seed staging (trusted) and production (trusted) devboxes.
	stagingBox := remote.Devbox{
		ID:         "stage-box",
		Name:       "Staging",
		SSHHostID:  "ssh-stage",
		Host:       "stage.internal",
		Port:       22,
		User:       "dev",
		Supervisor: "systemd",
		Env:        "staging",
		Tunnels: []remote.TunnelSpec{
			{Name: "db", BindAddr: "127.0.0.1", LocalPort: 15432, RemoteHost: "127.0.0.1", RemotePort: 5432},
		},
	}
	if _, err := remMod.api.SaveRemote(stagingBox); err != nil {
		t.Fatalf("SaveRemote staging: %v", err)
	}
	if _, err := remMod.api.TrustRemote(stagingBox.ID); err != nil {
		t.Fatalf("TrustRemote staging: %v", err)
	}

	prodBox := remote.Devbox{
		ID:         "prod-box",
		Name:       "Production",
		SSHHostID:  "ssh-prod",
		Host:       "prod.internal",
		Port:       22,
		User:       "dev",
		Supervisor: "systemd",
		Env:        "production",
		Tunnels: []remote.TunnelSpec{
			{Name: "db", BindAddr: "127.0.0.1", LocalPort: 25432, RemoteHost: "127.0.0.1", RemotePort: 5432},
		},
	}
	if _, err := remMod.api.SaveRemote(prodBox); err != nil {
		t.Fatalf("SaveRemote prod: %v", err)
	}
	if _, err := remMod.api.TrustRemote(prodBox.ID); err != nil {
		t.Fatalf("TrustRemote prod: %v", err)
	}

	// 1. Portable lockfile via RPC and CLI --portable.
	wsStage := t.TempDir()
	stageJSON := `{
		"schemaVersion": 8,
		"name": "stage-ws",
		"runtimes": {"php": "8.3"},
		"proxy": {"engine": "native", "httpPort": 8080, "httpsPort": 8443, "trafficCapture": true},
		"remote": {"devbox": "stage-box", "autoUse": true}
	}`
	if err := os.WriteFile(filepath.Join(wsStage, config.WorkspaceManifestFilename), []byte(stageJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	lf, err := wsMod.api.GenerateWorkspaceLockPortable(wsStage)
	if err != nil {
		t.Fatalf("GenerateWorkspaceLockPortable: %v", err)
	}
	if !lf.Portable || lf.Runtimes["php"].Path != "" {
		t.Fatalf("expected portable lockfile without Path, got %+v", lf)
	}
	if _, err := wsMod.CLICommands()[0].Run([]string{"lock", "--portable", wsStage}); err != nil {
		t.Fatalf("CLI workspace lock --portable: %v", err)
	}

	// 2. Trust + WorkspaceSwitch activates staging tunnels + proxy config + Bootstrap hydrates active dir.
	if _, err := wsMod.api.TrustWorkspace(wsStage); err != nil {
		t.Fatalf("TrustWorkspace stage: %v", err)
	}
	res, err := wsMod.api.WorkspaceSwitch(wsStage)
	if err != nil {
		t.Fatalf("WorkspaceSwitch stage: %v", err)
	}
	if res.ProxyApplied != "native+capture" {
		t.Fatalf("expected ProxyApplied=native+capture, got %+v", res)
	}
	if savedCfg.Proxy.Engine != "native" || savedCfg.Proxy.HTTPPort != 8080 || !savedCfg.Proxy.TrafficCapture {
		t.Fatalf("expected proxy settings persisted, got %+v", savedCfg.Proxy)
	}
	if len(res.RemoteTunnelsStarted) != 1 || len(ctrl.started) != 1 {
		t.Fatalf("expected staging tunnel started, got res=%+v started=%v", res, ctrl.started)
	}
	boot, ok := wsMod.Bootstrap(context.Background()).(map[string]any)
	if !ok || boot["activeWorkspace"] == "" {
		t.Fatalf("expected Bootstrap to return activeWorkspace, got %+v", boot)
	}

	// 3. WorkspaceDown stops started remote tunnels.
	if _, err := wsMod.api.WorkspaceDown(wsStage); err != nil {
		t.Fatalf("WorkspaceDown stage: %v", err)
	}
	if len(ctrl.stopped) == 0 {
		t.Fatal("expected WorkspaceDown to stop remote tunnels")
	}

	// 4. Production remote devbox MUST fail closed during automatic WorkspaceUp (confirmProd guard).
	wsProd := t.TempDir()
	prodJSON := `{
		"schemaVersion": 8,
		"name": "prod-ws",
		"remote": {"devbox": "prod-box", "autoUse": true}
	}`
	if err := os.WriteFile(filepath.Join(wsProd, config.WorkspaceManifestFilename), []byte(prodJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wsMod.api.TrustWorkspace(wsProd); err != nil {
		t.Fatalf("TrustWorkspace prod: %v", err)
	}
	beforeStarted := len(ctrl.started)
	prodRes, err := wsMod.api.WorkspaceUp(wsProd)
	if err != nil {
		t.Fatalf("WorkspaceUp prod: %v", err)
	}
	if len(ctrl.started) != beforeStarted {
		t.Fatalf("production tunnels must not auto-start without confirmProd, started=%v", ctrl.started)
	}
	foundProdGuard := false
	for _, e := range prodRes.Errors {
		if strings.Contains(strings.ToLower(e), "production") {
			foundProdGuard = true
		}
	}
	if !foundProdGuard {
		t.Fatalf("expected production confirmation warning in Errors, got %+v", prodRes.Errors)
	}
}
