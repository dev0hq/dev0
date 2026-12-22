package app

import (
	"context"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

type v4FakeTunnelCtrl struct {
	tunnels map[string]ssh.TunnelStatus
	starts  []string
}

func newV4FakeTunnelCtrl() *v4FakeTunnelCtrl {
	return &v4FakeTunnelCtrl{tunnels: make(map[string]ssh.TunnelStatus)}
}

func (f *v4FakeTunnelCtrl) StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	st := ssh.TunnelStatus{
		ID:         id,
		HostID:     hostID,
		Kind:       "local",
		LocalAddr:  "127.0.0.1",
		RemoteAddr: remoteAddr,
		Active:     true,
	}
	f.tunnels[id] = st
	f.starts = append(f.starts, id)
	return st, nil
}

func (f *v4FakeTunnelCtrl) StopTunnel(id string) error {
	delete(f.tunnels, id)
	return nil
}

func (f *v4FakeTunnelCtrl) ListTunnels() []ssh.TunnelStatus {
	out := make([]ssh.TunnelStatus, 0, len(f.tunnels))
	for _, st := range f.tunnels {
		out = append(out, st)
	}
	return out
}

func TestDevboxV4MigrationAndHostKeyFingerprintInvalidatesTrust(t *testing.T) {
	mod, db := newTestRemotesModule(t, nil)

	// Save a canonical SSHHost matching one legacy v3 devbox.
	existingSSH := store.SSHHost{
		ID:       "ssh_staging_1",
		Label:    "Staging Box",
		Host:     "staging.example.internal",
		Port:     2222,
		Username: "deploy",
		AuthType: "agent",
		Env:      "staging",
	}
	if err := db.SaveSSHHost(existingSSH); err != nil {
		t.Fatalf("SaveSSHHost: %v", err)
	}

	// Insert two legacy v3 rows directly into SQLite (schema_version=3, empty ssh_host_id).
	_, err := db.SQL().Exec(
		`INSERT INTO remote_devboxes (id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json, updated_at, schema_version, ssh_host_fingerprint)
		 VALUES
		 ('box-matched', 'Matched', 'staging.example.internal', 2222, 'deploy', 'staging', 'systemd', '', '["nginx.service"]', '[]', '2026-01-01T00:00:00Z', 3, ''),
		 ('box-inline', 'Inline Only', 'dev.example.internal', 22, 'dev', 'dev', 'systemd', '', '[]', '[]', '2026-01-01T00:00:00Z', 3, '')`,
	)
	if err != nil {
		t.Fatalf("seed legacy v3 rows: %v", err)
	}

	currentFP := "SHA256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mod.fingerprintLookup = func(_ string, _ int) (string, error) {
		return currentFP, nil
	}

	migrated, err := mod.api.MigrateLegacyDevboxes()
	if err != nil {
		t.Fatalf("MigrateLegacyDevboxes: %v", err)
	}
	if migrated != 2 {
		t.Fatalf("expected 2 migrated devboxes, got %d", migrated)
	}

	boxes, err := mod.api.ListRemotes()
	if err != nil || len(boxes) != 2 {
		t.Fatalf("ListRemotes after migration: len=%d err=%v", len(boxes), err)
	}
	byID := map[string]remote.Devbox{}
	for _, b := range boxes {
		byID[b.ID] = b
	}
	if byID["box-matched"].SSHHostID != "ssh_staging_1" || byID["box-matched"].SchemaVersion != remote.DevboxSchemaVersion {
		t.Fatalf("expected box-matched linked to ssh_staging_1 v4, got %+v", byID["box-matched"])
	}
	if byID["box-inline"].SSHHostID == "" || byID["box-inline"].SchemaVersion != remote.DevboxSchemaVersion {
		t.Fatalf("expected box-inline auto-created canonical SSHHost v4, got %+v", byID["box-inline"])
	}

	// Pin trust with fingerprint A -> succeeds.
	if _, err := mod.api.TrustRemote("box-matched"); err != nil {
		t.Fatalf("TrustRemote: %v", err)
	}
	if _, st, err := mod.RequireTrusted("box-matched"); err != nil || !st.Trusted {
		t.Fatalf("expected trusted with matching fingerprint, got st=%+v err=%v", st, err)
	}

	// Simulate SSH host key rotation -> fingerprint changes -> trust MUST fail closed!
	currentFP = "SHA256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, st, err := mod.RequireTrusted("box-matched"); err == nil || st.Trusted {
		t.Fatalf("expected host key rotation to invalidate trust, got st=%+v err=%v", st, err)
	}
}

func TestRemotesAutoTunnelRespectsConfigNeverProdAndExposesEndpoints(t *testing.T) {
	mod, db := newTestRemotesModule(t, nil)
	ctrl := newV4FakeTunnelCtrl()
	mod.tunnelCtrl = ctrl

	allowAuto := false
	mod.mu.Lock()
	mod.deps.Config = func() config.Config {
		return config.Config{
			Remotes: config.RemotesConfig{
				DefaultTimeoutSec: 30,
				AllowAutoTunnel:   allowAuto,
			},
		}
	}
	mod.mu.Unlock()

	for _, h := range []store.SSHHost{
		{ID: "ssh_dev", Label: "Dev", Host: "dev.internal", Port: 22, Username: "dev", AuthType: "agent", Env: "local"},
		{ID: "ssh_prod", Label: "Prod", Host: "prod.internal", Port: 22, Username: "deploy", AuthType: "agent", Env: "production"},
	} {
		if err := db.SaveSSHHost(h); err != nil {
			t.Fatal(err)
		}
	}

	devBox := remote.Devbox{
		ID:         "dev-box",
		Name:       "Dev Box",
		Host:       "dev.internal",
		Port:       22,
		User:       "dev",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_dev",
		Tunnels: []remote.TunnelSpec{
			{Name: "pg", LocalPort: 15432, RemotePort: 5432},
			{Name: "cache", LocalPort: 16379, RemotePort: 6379},
		},
	}
	prodBox := remote.Devbox{
		ID:         "prod-box",
		Name:       "Prod Box",
		Host:       "prod.internal",
		Port:       22,
		User:       "deploy",
		Env:        "production",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_prod",
		Tunnels:    []remote.TunnelSpec{{Name: "prod-pg", LocalPort: 25432, RemotePort: 5432}},
	}
	untrustedBox := remote.Devbox{
		ID:         "untrusted-dev",
		Name:       "Untrusted Dev",
		Host:       "dev.internal",
		Port:       22,
		User:       "dev",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_dev",
		Tunnels:    []remote.TunnelSpec{{Name: "mysql", LocalPort: 13306, RemotePort: 3306}},
	}
	for _, b := range []remote.Devbox{devBox, prodBox, untrustedBox} {
		if _, err := mod.api.SaveRemote(b); err != nil {
			t.Fatalf("SaveRemote %s: %v", b.ID, err)
		}
	}
	// Trust dev-box and prod-box (leave untrusted-dev untrusted).
	if _, err := mod.api.TrustRemote("dev-box"); err != nil {
		t.Fatal(err)
	}
	if _, err := mod.api.TrustRemote("prod-box"); err != nil {
		t.Fatal(err)
	}

	// 1. allowAutoTunnel=false -> zero tunnels started on Start().
	mod.Start(context.Background())
	if len(ctrl.starts) != 0 {
		t.Fatalf("expected 0 auto-tunnels when allowAutoTunnel=false, got %v", ctrl.starts)
	}

	// 2. allowAutoTunnel=true -> starts dev-box ONLY (never prod-box, never untrusted-dev).
	allowAuto = true
	started, err := mod.api.AutoStartRemoteTunnels()
	if err != nil {
		t.Fatalf("AutoStartRemoteTunnels: %v", err)
	}
	if len(started) != 2 {
		t.Fatalf("expected exactly 2 dev-box tunnels auto-started, got %+v", started)
	}
	for _, st := range started {
		if st.HostID == "ssh_prod" {
			t.Fatalf("production devbox MUST NEVER be auto-tunneled: %+v", st)
		}
	}

	// 3. ListActiveTunneledEndpoints exposes postgres and redis endpoints cleanly.
	endpoints, err := mod.api.ListActiveTunneledEndpoints()
	if err != nil {
		t.Fatalf("ListActiveTunneledEndpoints: %v", err)
	}
	if len(endpoints) != 2 {
		t.Fatalf("expected 2 active tunneled endpoints, got %+v", endpoints)
	}
	kinds := map[string]bool{}
	for _, ep := range endpoints {
		kinds[ep.Kind] = true
		if !ep.Active || ep.DevboxID != "dev-box" {
			t.Fatalf("unexpected tunneled endpoint: %+v", ep)
		}
	}
	if !kinds["postgres"] || !kinds["redis"] {
		t.Fatalf("expected postgres and redis endpoints, got %+v", endpoints)
	}
}
