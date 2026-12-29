package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
)

type daemonRemoteTunnelController struct {
	deps Deps
}

func (d *daemonRemoteTunnelController) useDaemon() bool {
	if d.deps.Config == nil {
		return false
	}
	cfg := d.deps.Config()
	return cfg.Daemon.Enabled && DaemonOwnershipConfigFromConfig(cfg.Daemon).OwnTunnels
}

func (d *daemonRemoteTunnelController) sshFallback() *SSHModule {
	if d.deps.Host == nil {
		return nil
	}
	if modAny, ok := d.deps.Host.Get("ssh"); ok {
		if sm, ok := modAny.(*SSHModule); ok {
			return sm
		}
	}
	return nil
}

func (d *daemonRemoteTunnelController) StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	return d.StartTunnelWithMeta(id, hostID, localPort, remoteAddr, RemoteTunnelMeta{Kind: "local"})
}

func (d *daemonRemoteTunnelController) StartTunnelWithMeta(id, hostID string, localPort int, remoteAddr string, meta RemoteTunnelMeta) (ssh.TunnelStatus, error) {
	kind, err := remote.NormalizeTunnelKind(meta.Kind)
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	localAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(localPort))
	if d.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		rec, err := UpDaemonTunnel(ctx, "", daemon.TunnelUpRequest{
			ID:          id,
			HostID:      hostID,
			Kind:        kind,
			LocalAddr:   localAddr,
			RemoteAddr:  remoteAddr,
			Env:         meta.Env,
			ConfirmProd: meta.ConfirmProd,
		})
		if err == nil {
			return ssh.TunnelStatus{ID: rec.ID, HostID: rec.HostID, Kind: rec.Kind, LocalAddr: rec.LocalAddr, RemoteAddr: rec.RemoteAddr, Active: rec.State == "up", StartedAt: rec.StartedAt}, nil
		}
		var ipcErr *daemon.IPCError
		if errors.As(err, &ipcErr) || errors.Is(err, daemon.ErrTunnelAuthLocked) {
			return ssh.TunnelStatus{}, err
		}
	}
	if sm := d.sshFallback(); sm != nil {
		if kind == "local" {
			return sm.StartTunnel(id, hostID, localPort, remoteAddr)
		}
		mgr, _, sErr := sm.state()
		if sErr != nil {
			return ssh.TunnelStatus{}, sErr
		}
		st, tErr := mgr.StartTunnelByKind(id, hostID, kind, localAddr, remoteAddr)
		if tErr != nil {
			return ssh.TunnelStatus{}, wrapTOFU(tErr)
		}
		return st, nil
	}
	return ssh.TunnelStatus{}, errors.New("SSH module unavailable for remote tunnels")
}

func (d *daemonRemoteTunnelController) StopTunnel(id string) error {
	if d.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		if _, err := DownDaemonTunnel(ctx, "", id); err == nil {
			return nil
		}
	}
	if sm := d.sshFallback(); sm != nil {
		return sm.StopTunnel(id)
	}
	return errors.New("SSH module unavailable for remote tunnels")
}

func (d *daemonRemoteTunnelController) ListTunnels() []ssh.TunnelStatus {
	if d.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
		defer cancel()
		if recs, err := ListDaemonTunnels(ctx, ""); err == nil {
			out := make([]ssh.TunnelStatus, 0, len(recs))
			for _, r := range recs {
				if r.State == "up" {
					out = append(out, ssh.TunnelStatus{ID: r.ID, HostID: r.HostID, Kind: r.Kind, LocalAddr: r.LocalAddr, RemoteAddr: r.RemoteAddr, Active: true, StartedAt: r.StartedAt})
				}
			}
			return out
		}
	}
	if sm := d.sshFallback(); sm != nil {
		return sm.ListTunnels()
	}
	return nil
}

func hasConfirmProdFlag(args []string) bool {
	for _, a := range args {
		if strings.TrimSpace(a) == "--confirm-prod" {
			return true
		}
	}
	return false
}

type sqliteRemoteTrustBackend struct {
	db *sql.DB
}

func (b *sqliteRemoteTrustBackend) Get(id string) (remote.TrustRecord, bool, error) {
	var rec remote.TrustRecord
	err := b.db.QueryRowContext(context.Background(),
		`SELECT id, spec_sha256, approved_at FROM trusted_remotes WHERE id = ?`,
		id,
	).Scan(&rec.ID, &rec.SpecSHA256, &rec.ApprovedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return remote.TrustRecord{}, false, nil
		}
		return remote.TrustRecord{}, false, err
	}
	return rec, true, nil
}

func (b *sqliteRemoteTrustBackend) Put(rec remote.TrustRecord) error {
	_, err := b.db.ExecContext(context.Background(),
		`INSERT INTO trusted_remotes (id, spec_sha256, approved_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET spec_sha256 = excluded.spec_sha256, approved_at = excluded.approved_at`,
		rec.ID, rec.SpecSHA256, rec.ApprovedAt,
	)
	return err
}

func (b *sqliteRemoteTrustBackend) Delete(id string) error {
	_, err := b.db.ExecContext(context.Background(), `DELETE FROM trusted_remotes WHERE id = ?`, id)
	return err
}

func requireRemotesDB(deps Deps) (*sql.DB, error) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil, errors.New("database unavailable")
	}
	return deps.DB.SQL(), nil
}

func loadRemoteDevbox(deps Deps, id string) (remote.Devbox, error) {
	sqlDB, err := requireRemotesDB(deps)
	if err != nil {
		return remote.Devbox{}, err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" || remote.HasControlChars(cleanID) {
		return remote.Devbox{}, fmt.Errorf("invalid devbox id %q", id)
	}
	var box remote.Devbox
	var servicesJSON, tunnelsJSON string
	err = sqlDB.QueryRowContext(context.Background(),
		`SELECT id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json, updated_at, schema_version, ssh_host_fingerprint
		 FROM remote_devboxes WHERE id = ?`,
		cleanID,
	).Scan(&box.ID, &box.Name, &box.Host, &box.Port, &box.User, &box.Env, &box.Supervisor, &box.SSHHostID, &servicesJSON, &tunnelsJSON, &box.UpdatedAt, &box.SchemaVersion, &box.SSHHostFingerprint)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return remote.Devbox{}, fmt.Errorf("remote devbox %q not found", cleanID)
		}
		return remote.Devbox{}, err
	}
	if err := json.Unmarshal([]byte(servicesJSON), &box.Services); err != nil {
		return remote.Devbox{}, fmt.Errorf("decode remote services for %q: %w", cleanID, err)
	}
	if err := json.Unmarshal([]byte(tunnelsJSON), &box.Tunnels); err != nil {
		return remote.Devbox{}, fmt.Errorf("decode remote tunnels for %q: %w", cleanID, err)
	}
	if box.Services == nil {
		box.Services = []string{}
	}
	if box.Tunnels == nil {
		box.Tunnels = []remote.TunnelSpec{}
	}
	return box, nil
}

func ensureDeclaredService(box remote.Devbox, unit string) error {
	if len(box.Services) == 0 {
		return nil
	}
	for _, svc := range box.Services {
		if svc == unit {
			return nil
		}
	}
	return fmt.Errorf("service %q is not declared in devbox %q", unit, box.ID)
}
