package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// RemoteStatusReport summarizes devbox trust verification and live remote service status.
type RemoteStatusReport struct {
	ID         string                 `json:"id"`
	Name       string                 `json:"name"`
	Host       string                 `json:"host"`
	Port       int                    `json:"port"`
	User       string                 `json:"user"`
	Env        string                 `json:"env"`
	Supervisor string                 `json:"supervisor"`
	Trust      remote.TrustStatus     `json:"trust"`
	Services   []remote.RemoteService `json:"services"`
	Output     string                 `json:"output,omitempty"`
	ExitCode   int                    `json:"exitCode"`
	DurationMs int64                  `json:"durationMs"`
	Error      string                 `json:"error,omitempty"`
}

// RemoteServiceActionResult reports the redacted outcome of a remote service control action.
type RemoteServiceActionResult struct {
	ID         string `json:"id"`
	Service    string `json:"service"`
	Action     string `json:"action"`
	Command    string `json:"command"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	DurationMs int64  `json:"durationMs"`
}

// RemoteLogsResult contains bounded, redacted log lines fetched from a remote service unit.
type RemoteLogsResult struct {
	ID         string   `json:"id"`
	Service    string   `json:"service"`
	Supervisor string   `json:"supervisor"`
	Lines      []string `json:"lines"`
	Truncated  bool     `json:"truncated"`
	ExitCode   int      `json:"exitCode"`
	DurationMs int64    `json:"durationMs"`
}

// RemoteCommandRunner executes a command against a saved SSH host ID.
type RemoteCommandRunner func(hostID, command string) (ssh.CommandResult, error)

// RemotesModule manages declarative remote SSH devboxes, fail-closed SHA-256 trust pinning,
// safe systemd/supervisord control, bounded log tailing, and loopback tunnel validation.
type RemotesModule struct {
	mu                sync.RWMutex
	active            bool
	deps              Deps
	api               *RemotesAPI
	runner            RemoteCommandRunner
	streamRunner      RemoteLogStreamRunner
	tunnelCtrl        RemoteTunnelController
	fingerprintLookup func(host string, port int) (string, error)
	logStreams        map[string]*remoteLogStream
}

var (
	_ Module      = (*RemotesModule)(nil)
	_ Migrator    = (*RemotesModule)(nil)
	_ RPCBinder   = (*RemotesModule)(nil)
	_ CLIProvider = (*RemotesModule)(nil)
)

// NewRemotesModule constructs the Remotes module.
func NewRemotesModule() *RemotesModule {
	m := &RemotesModule{}
	m.api = &RemotesAPI{m: m}
	return m
}

func (m *RemotesModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "remotes",
		Label:          "Remotes",
		Description:    "Remote SSH devboxes, pinned trust approval, systemd/supervisord control, and tunnel validation",
		Icon:           "server",
		Order:          16,
		DefaultEnabled: true,
	}
}

func (m *RemotesModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS trusted_remotes (
				id TEXT PRIMARY KEY,
				spec_sha256 TEXT NOT NULL,
				approved_at TEXT NOT NULL
			);
			CREATE TABLE IF NOT EXISTS remote_devboxes (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				host TEXT NOT NULL,
				port INTEGER NOT NULL,
				username TEXT NOT NULL,
				env TEXT NOT NULL DEFAULT 'dev',
				supervisor TEXT NOT NULL,
				ssh_host_id TEXT NOT NULL DEFAULT '',
				services_json TEXT NOT NULL DEFAULT '[]',
				tunnels_json TEXT NOT NULL DEFAULT '[]',
				updated_at TEXT NOT NULL
			);`,
		},
		{
			Version: 2,
			DDL: `ALTER TABLE remote_devboxes ADD COLUMN schema_version INTEGER NOT NULL DEFAULT 3;
			ALTER TABLE remote_devboxes ADD COLUMN ssh_host_fingerprint TEXT NOT NULL DEFAULT '';`,
		},
	}
}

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
	if d.useDaemon() {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		rec, err := UpDaemonTunnel(ctx, "", daemon.TunnelUpRequest{
			ID:         id,
			HostID:     hostID,
			Kind:       "local",
			LocalAddr:  "127.0.0.1:" + strconv.Itoa(localPort),
			RemoteAddr: remoteAddr,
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
		return sm.StartTunnel(id, hostID, localPort, remoteAddr)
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

func (m *RemotesModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.active = true
	if m.logStreams == nil {
		m.logStreams = make(map[string]*remoteLogStream)
	}
	if m.tunnelCtrl == nil {
		m.tunnelCtrl = &daemonRemoteTunnelController{deps: deps}
	}
	m.mu.Unlock()
	return nil
}

func (m *RemotesModule) Close() error {
	m.mu.Lock()
	m.active = false
	streams := make([]*remoteLogStream, 0, len(m.logStreams))
	for id, st := range m.logStreams {
		streams = append(streams, st)
		delete(m.logStreams, id)
	}
	m.mu.Unlock()
	for _, st := range streams {
		st.cancel()
	}
	return nil
}

func (m *RemotesModule) Service() application.Service {
	return application.NewService(m.api)
}

func (m *RemotesModule) state() (Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.active {
		return Deps{}, moduleDisabledError("remotes")
	}
	return m.deps, nil
}

func (m *RemotesModule) trustStore(deps Deps) *remote.TrustStore {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return remote.NewTrustStore(nil)
	}
	return remote.NewTrustStore(&sqliteRemoteTrustBackend{db: deps.DB.SQL()})
}

func (m *RemotesModule) logEvent(deps Deps, level, msg string) {
	if deps.Log != nil {
		deps.Log("remotes", level, store.Redact(msg))
	}
}

func (m *RemotesModule) runSSH(deps Deps, hostID, command string) (ssh.CommandResult, error) {
	m.mu.RLock()
	runner := m.runner
	m.mu.RUnlock()
	if runner != nil {
		return runner(hostID, command)
	}
	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("ssh"); ok {
			if sm, ok := modAny.(*SSHModule); ok {
				mgr, _, err := sm.state()
				if err != nil {
					return ssh.CommandResult{}, err
				}
				return mgr.RunCommand(hostID, command)
			}
		}
	}
	return ssh.CommandResult{}, errors.New("SSH module unavailable")
}

// RequireTrusted loads the saved devbox by ID and fails closed unless its canonical
// spec SHA-256 (including live SSH host key fingerprint) matches a pinned approval record in trusted_remotes.
func (m *RemotesModule) RequireTrusted(id string) (remote.Devbox, remote.TrustStatus, error) {
	deps, err := m.state()
	if err != nil {
		return remote.Devbox{}, remote.TrustStatus{}, err
	}
	box, err := loadRemoteDevbox(deps, id)
	if err != nil {
		return remote.Devbox{}, remote.TrustStatus{ID: strings.TrimSpace(id), Trusted: false, Reason: err.Error()}, err
	}
	box = m.resolveCanonicalDevbox(deps, box)
	status, err := m.trustStore(deps).RequireTrusted(box)
	if err != nil {
		return box, status, err
	}
	return box, status, nil
}

func (m *RemotesModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "remote",
			Summary: "Manage remote SSH devboxes: remote <list|trust|revoke|status|service|tunnels|sync> [...]",
			Run: func(args []string) (any, error) {
				if len(args) == 0 {
					return nil, errors.New("usage: dev0 --cli remote <list|trust|revoke|status|service|tunnels|sync> [...]")
				}
				sub := strings.ToLower(strings.TrimSpace(args[0]))
				switch sub {
				case "list":
					return m.api.ListRemotes()
				case "trust":
					if len(args) < 2 {
						return nil, errors.New("usage: dev0 --cli remote trust <id>")
					}
					return m.api.TrustRemote(args[1])
				case "revoke":
					if len(args) < 2 {
						return nil, errors.New("usage: dev0 --cli remote revoke <id>")
					}
					if err := m.api.RevokeRemoteTrust(args[1]); err != nil {
						return nil, err
					}
					return map[string]any{"revoked": true, "id": args[1]}, nil
				case "status":
					if len(args) < 2 {
						return nil, errors.New("usage: dev0 --cli remote status <id>")
					}
					return m.api.CheckRemoteStatus(args[1])
				case "service":
					if len(args) < 4 {
						return nil, errors.New("usage: dev0 --cli remote service <id> <service> <status|start|stop|restart> [--confirm-prod]")
					}
					confirmProd := hasConfirmProdFlag(args[4:])
					return m.api.ControlRemoteService(args[1], args[2], args[3], confirmProd)
				case "tunnels":
					if len(args) < 2 {
						return nil, errors.New("usage: dev0 --cli remote tunnels <up|down> <id> [--confirm-prod]")
					}
					switch strings.ToLower(strings.TrimSpace(args[1])) {
					case "up":
						if len(args) < 3 {
							return nil, errors.New("usage: dev0 --cli remote tunnels up <id> [--confirm-prod]")
						}
						return m.api.StartRemoteTunnels(args[2], hasConfirmProdFlag(args[3:]))
					case "down":
						if len(args) < 3 {
							return nil, errors.New("usage: dev0 --cli remote tunnels down <id>")
						}
						n, err := m.api.StopRemoteTunnels(args[2])
						if err != nil {
							return nil, err
						}
						return map[string]any{"stopped": n, "id": args[2]}, nil
					default:
						confirmProd := hasConfirmProdFlag(args[2:])
						return m.api.ValidateRemoteTunnels(args[1], confirmProd)
					}
				case "sync":
					dir := ""
					if len(args) >= 2 {
						dir = args[1]
					}
					return m.api.SyncWorkspaceRemotes(dir)
				default:
					return nil, fmt.Errorf("unknown remote subcommand %q (use list, trust, revoke, status, service, tunnels, or sync)", args[0])
				}
			},
		},
	}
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
	err := b.db.QueryRow(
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
	_, err := b.db.Exec(
		`INSERT INTO trusted_remotes (id, spec_sha256, approved_at)
		 VALUES (?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET spec_sha256 = excluded.spec_sha256, approved_at = excluded.approved_at`,
		rec.ID, rec.SpecSHA256, rec.ApprovedAt,
	)
	return err
}

func (b *sqliteRemoteTrustBackend) Delete(id string) error {
	_, err := b.db.Exec(`DELETE FROM trusted_remotes WHERE id = ?`, id)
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
	err = sqlDB.QueryRow(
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

// RemotesAPI exposes remote SSH devbox management, trust pinning, safe service control,
// bounded log tailing, and tunnel validation RPC methods to Wails.
type RemotesAPI struct {
	m *RemotesModule
}

// ListRemotes returns all saved remote devboxes (credentials are never stored here).
func (api *RemotesAPI) ListRemotes() ([]remote.Devbox, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	sqlDB, err := requireRemotesDB(deps)
	if err != nil {
		return nil, err
	}
	rows, err := sqlDB.Query(
		`SELECT id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json, updated_at, schema_version, ssh_host_fingerprint
		 FROM remote_devboxes ORDER BY name, id`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]remote.Devbox, 0)
	for rows.Next() {
		var box remote.Devbox
		var servicesJSON, tunnelsJSON string
		if err := rows.Scan(&box.ID, &box.Name, &box.Host, &box.Port, &box.User, &box.Env, &box.Supervisor, &box.SSHHostID, &servicesJSON, &tunnelsJSON, &box.UpdatedAt, &box.SchemaVersion, &box.SSHHostFingerprint); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(servicesJSON), &box.Services); err != nil {
			return nil, fmt.Errorf("decode remote services for %q: %w", box.ID, err)
		}
		if err := json.Unmarshal([]byte(tunnelsJSON), &box.Tunnels); err != nil {
			return nil, fmt.Errorf("decode remote tunnels for %q: %w", box.ID, err)
		}
		if box.Services == nil {
			box.Services = []string{}
		}
		if box.Tunnels == nil {
			box.Tunnels = []remote.TunnelSpec{}
		}
		out = append(out, box)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	for i := range out {
		out[i] = api.m.resolveCanonicalDevbox(deps, out[i])
	}
	return out, nil
}

// SaveRemote validates and persists a devbox specification without credentials.
// Changing any canonical spec field automatically invalidates pinned trust on next check.
func (api *RemotesAPI) SaveRemote(box remote.Devbox) (remote.Devbox, error) {
	deps, err := api.m.state()
	if err != nil {
		return remote.Devbox{}, err
	}
	sqlDB, err := requireRemotesDB(deps)
	if err != nil {
		return remote.Devbox{}, err
	}
	box = api.m.resolveCanonicalDevbox(deps, box)
	norm, err := remote.NormalizeDevbox(box)
	if err != nil {
		return remote.Devbox{}, err
	}
	norm.SchemaVersion = remote.DevboxSchemaVersion
	norm.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	servicesJSON, err := json.Marshal(norm.Services)
	if err != nil {
		return remote.Devbox{}, err
	}
	tunnelsJSON, err := json.Marshal(norm.Tunnels)
	if err != nil {
		return remote.Devbox{}, err
	}
	_, err = sqlDB.Exec(
		`INSERT INTO remote_devboxes (id, name, host, port, username, env, supervisor, ssh_host_id, services_json, tunnels_json, updated_at, schema_version, ssh_host_fingerprint)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		 name=excluded.name, host=excluded.host, port=excluded.port, username=excluded.username,
		 env=excluded.env, supervisor=excluded.supervisor, ssh_host_id=excluded.ssh_host_id,
		 services_json=excluded.services_json, tunnels_json=excluded.tunnels_json, updated_at=excluded.updated_at,
		 schema_version=excluded.schema_version, ssh_host_fingerprint=excluded.ssh_host_fingerprint`,
		norm.ID, norm.Name, norm.Host, norm.Port, norm.User, norm.Env, norm.Supervisor, norm.SSHHostID,
		string(servicesJSON), string(tunnelsJSON), norm.UpdatedAt, norm.SchemaVersion, norm.SSHHostFingerprint,
	)
	if err != nil {
		return remote.Devbox{}, err
	}
	api.m.logEvent(deps, "ok", fmt.Sprintf("saved remote devbox %s (%s)", norm.ID, norm.Env))
	return norm, nil
}

// DeleteRemote deletes a saved devbox and removes any pinned trust record.
func (api *RemotesAPI) DeleteRemote(id string) error {
	deps, err := api.m.state()
	if err != nil {
		return err
	}
	sqlDB, err := requireRemotesDB(deps)
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if cleanID == "" || remote.HasControlChars(cleanID) {
		return fmt.Errorf("invalid devbox id %q", id)
	}
	if _, err := sqlDB.Exec(`DELETE FROM trusted_remotes WHERE id = ?`, cleanID); err != nil {
		return err
	}
	if _, err := sqlDB.Exec(`DELETE FROM remote_devboxes WHERE id = ?`, cleanID); err != nil {
		return err
	}
	return nil
}

// TrustRemote pins approval for a saved devbox to the SHA-256 of its canonical spec.
func (api *RemotesAPI) TrustRemote(id string) (remote.TrustRecord, error) {
	deps, err := api.m.state()
	if err != nil {
		return remote.TrustRecord{}, err
	}
	if _, err := requireRemotesDB(deps); err != nil {
		return remote.TrustRecord{}, err
	}
	box, err := loadRemoteDevbox(deps, id)
	if err != nil {
		return remote.TrustRecord{}, err
	}
	box = api.m.resolveCanonicalDevbox(deps, box)
	rec, err := api.m.trustStore(deps).Trust(box)
	if err != nil {
		return remote.TrustRecord{}, err
	}
	api.m.logEvent(deps, "ok", fmt.Sprintf("trusted remote devbox %s (%s)", box.ID, rec.SpecSHA256[:12]))
	return rec, nil
}

// RevokeRemoteTrust removes pinned trust approval for id.
func (api *RemotesAPI) RevokeRemoteTrust(id string) error {
	deps, err := api.m.state()
	if err != nil {
		return err
	}
	if _, err := requireRemotesDB(deps); err != nil {
		return err
	}
	if err := api.m.trustStore(deps).Revoke(id); err != nil {
		return err
	}
	api.m.logEvent(deps, "info", fmt.Sprintf("revoked trust for remote devbox %s", strings.TrimSpace(id)))
	return nil
}

// CheckRemoteStatus verifies trust (fail-closed) before querying remote service status over SSH.
func (api *RemotesAPI) CheckRemoteStatus(id string) (RemoteStatusReport, error) {
	deps, err := api.m.state()
	if err != nil {
		return RemoteStatusReport{}, err
	}
	box, trust, err := api.m.RequireTrusted(id)
	report := RemoteStatusReport{
		ID:         box.ID,
		Name:       box.Name,
		Host:       box.Host,
		Port:       box.Port,
		User:       box.User,
		Env:        box.Env,
		Supervisor: box.Supervisor,
		Trust:      trust,
		Services:   []remote.RemoteService{},
	}
	if err != nil {
		report.Error = err.Error()
		return report, err
	}
	if box.SSHHostID == "" {
		err = fmt.Errorf("remote devbox %q has no sshHostId configured", box.ID)
		report.Error = err.Error()
		return report, err
	}
	cmd, err := remote.BuildListServicesCommand(box.Supervisor)
	if err != nil {
		report.Error = err.Error()
		return report, err
	}
	res, err := api.m.runSSH(deps, box.SSHHostID, cmd)
	if err != nil {
		err = wrapTOFU(err)
		report.Error = err.Error()
		return report, err
	}
	report.ExitCode = res.ExitCode
	report.DurationMs = res.DurationMs
	report.Output = store.Redact(res.Output)
	report.Services = remote.ParseServicesForSupervisor(box.Supervisor, res.Output)
	return report, nil
}

// ControlRemoteService runs a validated systemd/supervisord action on a declared service.
// It fails closed unless the devbox passes RequireTrusted AND (for prod/production) confirmProd is true.
func (api *RemotesAPI) ControlRemoteService(id, service, action string, confirmProd bool) (RemoteServiceActionResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return RemoteServiceActionResult{}, err
	}
	box, _, err := api.m.RequireTrusted(id)
	if err != nil {
		return RemoteServiceActionResult{}, err
	}
	if remote.IsProdEnv(box.Env) && !confirmProd {
		return RemoteServiceActionResult{}, fmt.Errorf("remote service action on production devbox %q requires explicit confirmProd=true", box.ID)
	}
	unit, err := remote.ValidateServiceName(service)
	if err != nil {
		return RemoteServiceActionResult{}, err
	}
	if err := ensureDeclaredService(box, unit); err != nil {
		return RemoteServiceActionResult{}, err
	}
	act, err := remote.ValidateServiceAction(action)
	if err != nil {
		return RemoteServiceActionResult{}, err
	}
	cmd, err := remote.BuildServiceCommand(box.Supervisor, act, unit)
	if err != nil {
		return RemoteServiceActionResult{}, err
	}
	if box.SSHHostID == "" {
		return RemoteServiceActionResult{}, fmt.Errorf("remote devbox %q has no sshHostId configured", box.ID)
	}
	res, err := api.m.runSSH(deps, box.SSHHostID, cmd)
	if err != nil {
		return RemoteServiceActionResult{}, wrapTOFU(err)
	}
	api.m.logEvent(deps, "info", fmt.Sprintf("remote %s %s %s (exit %d)", box.ID, act, unit, res.ExitCode))
	return RemoteServiceActionResult{
		ID:         box.ID,
		Service:    unit,
		Action:     act,
		Command:    store.Redact(cmd),
		Output:     store.Redact(res.Output),
		ExitCode:   res.ExitCode,
		DurationMs: res.DurationMs,
	}, nil
}

// GetRemoteLogs fetches bounded, redacted log lines for a declared service on a trusted devbox.
func (api *RemotesAPI) GetRemoteLogs(id, service string, lines int) (RemoteLogsResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return RemoteLogsResult{}, err
	}
	box, _, err := api.m.RequireTrusted(id)
	if err != nil {
		return RemoteLogsResult{}, err
	}
	unit, err := remote.ValidateServiceName(service)
	if err != nil {
		return RemoteLogsResult{}, err
	}
	if err := ensureDeclaredService(box, unit); err != nil {
		return RemoteLogsResult{}, err
	}
	normLines, err := remote.NormalizeLogLines(lines)
	if err != nil {
		return RemoteLogsResult{}, err
	}
	cmd, err := remote.BuildLogsCommand(box.Supervisor, unit, normLines)
	if err != nil {
		return RemoteLogsResult{}, err
	}
	if box.SSHHostID == "" {
		return RemoteLogsResult{}, fmt.Errorf("remote devbox %q has no sshHostId configured", box.ID)
	}
	res, err := api.m.runSSH(deps, box.SSHHostID, cmd)
	if err != nil {
		return RemoteLogsResult{}, wrapTOFU(err)
	}
	parsed, truncated := remote.ParseLogLines(res.Output, normLines, store.Redact)
	return RemoteLogsResult{
		ID:         box.ID,
		Service:    unit,
		Supervisor: box.Supervisor,
		Lines:      parsed,
		Truncated:  truncated,
		ExitCode:   res.ExitCode,
		DurationMs: res.DurationMs,
	}, nil
}

// ValidateRemoteTunnels validates a devbox's declarative loopback-only tunnel matrix
// and enforces confirmProd for production environments.
func (api *RemotesAPI) ValidateRemoteTunnels(id string, confirmProd bool) (remote.TunnelValidationResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return remote.TunnelValidationResult{}, err
	}
	box, err := loadRemoteDevbox(deps, id)
	if err != nil {
		return remote.TunnelValidationResult{}, err
	}
	return remote.ValidateTunnels(box.Tunnels, box.Env, confirmProd), nil
}
