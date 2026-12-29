package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

var _ Starter = (*RemotesModule)(nil)

// lookupSSHHostFingerprint resolves the pinned known_hosts SHA-256 fingerprint for host:port.
func (m *RemotesModule) lookupSSHHostFingerprint(deps Deps, host string, port int) string {
	m.mu.RLock()
	fn := m.fingerprintLookup
	m.mu.RUnlock()
	if fn != nil {
		if fp, err := fn(host, port); err == nil {
			return strings.TrimSpace(fp)
		}
		return ""
	}
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("ssh"); ok {
			if sm, ok := modAny.(*SSHModule); ok {
				if fp, err := sm.HostFingerprint(host, port); err == nil {
					return strings.TrimSpace(fp)
				}
			}
		}
	}
	return ""
}

// resolveCanonicalDevbox resolves missing host/port/user from the linked canonical SSHHost
// when SSHHostID is set, and refreshes SSHHostFingerprint from known_hosts so host key
// rotation always invalidates SHA-256 trust.
func (m *RemotesModule) resolveCanonicalDevbox(deps Deps, box remote.Devbox) remote.Devbox {
	if strings.TrimSpace(box.SSHHostID) != "" && deps.DB != nil {
		if h, found, err := deps.DB.GetSSHHost(box.SSHHostID); err == nil && found {
			if strings.TrimSpace(box.Host) == "" && strings.TrimSpace(h.Host) != "" {
				box.Host = strings.TrimSpace(h.Host)
			}
			if box.Port <= 0 && h.Port > 0 {
				box.Port = h.Port
			}
			if strings.TrimSpace(box.User) == "" && strings.TrimSpace(h.Username) != "" {
				box.User = strings.TrimSpace(h.Username)
			}
		}
	}
	if strings.TrimSpace(box.Host) != "" {
		port := box.Port
		if port <= 0 {
			port = 22
		}
		if fp := m.lookupSSHHostFingerprint(deps, box.Host, port); fp != "" {
			box.SSHHostFingerprint = fp
		}
	}
	if box.SchemaVersion <= 0 {
		box.SchemaVersion = remote.DevboxSchemaVersion
	}
	return box
}

// Start runs on module startup: auto-migrates legacy v3 devboxes to canonical v4 SSHHost references
// and, if config.remotes.allowAutoTunnel is enabled, starts tunnels for trusted non-production devboxes.
func (m *RemotesModule) Start(_ context.Context) {
	if _, err := m.api.MigrateLegacyDevboxes(); err != nil {
		if deps, derr := m.state(); derr == nil {
			m.logEvent(deps, "warn", fmt.Sprintf("v3->v4 devbox migration warning: %v", err))
		}
	}
	_, _ = m.api.AutoStartRemoteTunnels()
}

// MigrateLegacyDevboxes upgrades any saved v3 devboxes storing inline host/port/user (missing sshHostId
// or schema_version < 4) to canonical v4 Devbox entries linked to a saved SSHHost record.
func (api *RemotesAPI) MigrateLegacyDevboxes() (int, error) {
	deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	sqlDB, err := requireRemotesDB(deps)
	if err != nil {
		return 0, err
	}
	boxes, err := api.ListRemotes()
	if err != nil {
		return 0, err
	}
	var sshHosts []store.SSHHost
	if deps.DB != nil {
		sshHosts, _ = deps.DB.ListSSHHosts()
	}

	resolver := func(host string, port int, user string) (string, string, bool) {
		for _, h := range sshHosts {
			hPort := h.Port
			if hPort <= 0 {
				hPort = 22
			}
			if strings.EqualFold(strings.TrimSpace(h.Host), host) && hPort == port && (user == "" || strings.EqualFold(strings.TrimSpace(h.Username), user)) {
				fp := api.m.lookupSSHHostFingerprint(deps, h.Host, hPort)
				return h.ID, fp, true
			}
		}
		// Auto-create a secret-free canonical SSHHost entry for legacy inline devboxes.
		if deps.DB == nil {
			return "", "", false
		}
		id, rerr := store.NewSecretRef("ssh")
		if rerr != nil {
			return "", "", false
		}
		created := store.SSHHost{
			ID:        id,
			Label:     host,
			Host:      host,
			Port:      port,
			Username:  user,
			AuthType:  "agent",
			Env:       "local",
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if serr := deps.DB.SaveSSHHost(created); serr != nil {
			return "", "", false
		}
		sshHosts = append(sshHosts, created)
		fp := api.m.lookupSSHHostFingerprint(deps, created.Host, created.Port)
		return created.ID, fp, true
	}

	migrated := 0
	for _, box := range boxes {
		upgraded, changed := remote.MigrateDevboxV3ToV4(box, resolver)
		if !changed {
			continue
		}
		upgraded.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		if _, err := sqlDB.ExecContext(context.Background(),
			`UPDATE remote_devboxes SET ssh_host_id = ?, schema_version = ?, ssh_host_fingerprint = ?, updated_at = ? WHERE id = ?`,
			upgraded.SSHHostID, upgraded.SchemaVersion, upgraded.SSHHostFingerprint, upgraded.UpdatedAt, upgraded.ID,
		); err != nil {
			return migrated, fmt.Errorf("migrate devbox %q to v4: %w", upgraded.ID, err)
		}
		migrated++
	}
	if migrated > 0 {
		api.m.logEvent(deps, "ok", fmt.Sprintf("migrated %d legacy remote devbox(es) to canonical v4 SSHHost links", migrated))
	}
	return migrated, nil
}

// AutoStartRemoteTunnels checks config.remotes.allowAutoTunnel and starts declared tunnels for
// trusted, non-production devboxes. Production devboxes (env == "prod" / "production") are
// STRICTLY skipped and NEVER auto-tunneled without interactive confirmation.
func (api *RemotesAPI) AutoStartRemoteTunnels() ([]ssh.TunnelStatus, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.Config == nil || !deps.Config().Remotes.AllowAutoTunnel {
		return []ssh.TunnelStatus{}, nil
	}
	boxes, err := api.ListRemotes()
	if err != nil {
		return nil, err
	}
	started := make([]ssh.TunnelStatus, 0)
	for _, box := range boxes {
		if len(box.Tunnels) == 0 {
			continue
		}
		if remote.IsProdEnv(box.Env) {
			api.m.logEvent(deps, "warn", fmt.Sprintf("skipped auto-tunnel for production devbox %q (interactive confirmation required)", box.ID))
			continue
		}
		if _, _, terr := api.m.RequireTrusted(box.ID); terr != nil {
			continue
		}
		tunnels, serr := api.StartRemoteTunnels(box.ID, false)
		if serr != nil {
			api.m.logEvent(deps, "warn", fmt.Sprintf("auto-tunnel for %q skipped: %v", box.ID, serr))
			continue
		}
		started = append(started, tunnels...)
	}
	return started, nil
}

// ListActiveTunneledEndpoints returns all currently active local loopback endpoints forwarded to
// remote devboxes (tagged by inferred kind: postgres, mysql, redis, http, tcp) for DB/Redis discovery.
func (api *RemotesAPI) ListActiveTunneledEndpoints() ([]remote.TunneledEndpoint, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	boxes, err := api.ListRemotes()
	if err != nil {
		return nil, err
	}
	ctrl, err := api.m.tunnelController(deps)
	if err != nil || ctrl == nil {
		return []remote.TunneledEndpoint{}, nil
	}
	activeIDs := make(map[string]bool)
	for _, t := range ctrl.ListTunnels() {
		if t.Active {
			activeIDs[t.ID] = true
		}
	}
	endpoints := make([]remote.TunneledEndpoint, 0)
	for _, box := range boxes {
		for _, spec := range box.Tunnels {
			tid := remoteTunnelID(box.ID, spec.LocalPort)
			if !activeIDs[tid] {
				continue
			}
			endpoints = append(endpoints, remote.ClassifyTunneledEndpoint(box, spec, true))
		}
	}
	return endpoints, nil
}
