package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SavedTunnel persists a reusable local (-L), remote (-R), or SOCKS (-D) SSH tunnel profile.
type SavedTunnel struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	HostID     string `json:"hostId"`
	Kind       string `json:"kind"` // local | remote | socks
	LocalPort  int    `json:"localPort"`
	RemotePort int    `json:"remotePort"`
	RemoteAddr string `json:"remoteAddr"`
	LocalAddr  string `json:"localAddr"`
	CreatedAt  string `json:"createdAt"`
}

// SSHModule owns SSH hosts, TOFU verification, tunnels, SFTP, snippets, and interactive SSH PTY sessions.
type SSHModule struct {
	mu     sync.RWMutex
	deps   Deps
	sshMgr *ssh.Manager
	api    *SSHAPI
}

// NewSSHModule constructs the SSH module.
func NewSSHModule() *SSHModule {
	m := &SSHModule{}
	m.api = &SSHAPI{m: m}
	return m
}

func (m *SSHModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "ssh",
		Label:          "SSH",
		Description:    "Multi-tab SSH sessions, bastion hosts, SFTP, deploy snippets, share tunnels",
		Icon:           "ssh",
		Order:          40,
		DefaultEnabled: true,
		KeepAlive:      true,
	}
}

func (m *SSHModule) Init(deps Deps) error {
	mgr := ssh.NewManager(filepath.Join(deps.Paths.BaseDir, "known_hosts"), func(id string) (store.SSHHost, string, error) {
		h, ok, err := deps.DB.GetSSHHost(id)
		if err != nil {
			return store.SSHHost{}, "", err
		}
		if !ok {
			return store.SSHHost{}, "", fmt.Errorf("SSH host %q not found", id)
		}
		sec := ""
		if h.SecretRef != "" {
			sec, _ = deps.Secrets.Get(h.SecretRef)
		}
		return h, sec, nil
	})
	mgr.SetOnTunnelsChanged(func() {
		list := mgr.ListTunnels()
		Publish(deps.Bus, "ssh:tunnels-changed", list)
		if deps.EventsEmit != nil {
			deps.EventsEmit("ssh:tunnels-changed", list)
		}
	})
	mgr.SetOnHostStateChanged(func(ev ssh.HostStateEvent) {
		Publish(deps.Bus, "ssh:host-state", ev)
		if deps.EventsEmit != nil {
			deps.EventsEmit("ssh:host-state", ev)
		}
		if ev.State == "evicted" {
			deps.Log("ssh", "warn", fmt.Sprintf("SSH host %s disconnected (%s)", ev.HostID, ev.Reason))
		}
	})
	mgr.SetProxyCommandLookup(func(hostID string) (ssh.ProxyCommandConfig, error) {
		opts, err := loadSSHHostOptions(deps.DB, hostID)
		if err != nil {
			return ssh.ProxyCommandConfig{}, err
		}
		return ssh.ProxyCommandConfig{
			Command: opts.ProxyCommand,
			SHA256:  opts.ProxyCommandSHA256,
		}, nil
	})
	m.mu.Lock()
	m.deps = deps
	m.sshMgr = mgr
	m.mu.Unlock()
	return nil
}

func (m *SSHModule) Close() error {
	m.mu.Lock()
	mgr := m.sshMgr
	m.sshMgr = nil
	m.mu.Unlock()
	if mgr != nil {
		mgr.Close()
	}
	return nil
}

func (m *SSHModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS ssh_saved_tunnels (
				id TEXT PRIMARY KEY,
				label TEXT NOT NULL,
				host_id TEXT NOT NULL,
				kind TEXT NOT NULL DEFAULT 'local',
				local_port INTEGER NOT NULL DEFAULT 0,
				remote_port INTEGER NOT NULL DEFAULT 0,
				remote_addr TEXT NOT NULL DEFAULT '',
				local_addr TEXT NOT NULL DEFAULT '',
				created_at TEXT NOT NULL
			);`,
		},
		{
			Version: 2,
			DDL: `CREATE TABLE IF NOT EXISTS ssh_host_options (
				host_id TEXT PRIMARY KEY,
				proxy_command TEXT NOT NULL DEFAULT '',
				proxy_command_sha256 TEXT NOT NULL DEFAULT '',
				key_type TEXT NOT NULL DEFAULT '',
				updated_at TEXT NOT NULL DEFAULT ''
			);`,
		},
	}
}

func (m *SSHModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "ssh",
			Summary: "List saved SSH hosts",
			Run: func(_ []string) (any, error) {
				_, deps, err := m.state()
				if err != nil {
					return nil, err
				}
				return deps.DB.ListSSHHosts()
			},
		},
	}
}

func (m *SSHModule) Service() application.Service { return application.NewService(m.api) }

func (m *SSHModule) state() (*ssh.Manager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.sshMgr == nil {
		return nil, Deps{}, moduleDisabledError("ssh")
	}
	return m.sshMgr, m.deps, nil
}

// ReadKnownHosts reads known_hosts under the SSH manager lock.
func (m *SSHModule) ReadKnownHosts() (string, error) {
	mgr, _, err := m.state()
	if err != nil {
		return "", err
	}
	return mgr.ReadKnownHosts()
}

// RemoveKnownHost removes a single exact entry from known_hosts under the SSH manager lock.
func (m *SSHModule) RemoveKnownHost(targetLine string) (string, error) {
	mgr, _, err := m.state()
	if err != nil {
		return "", err
	}
	return mgr.RemoveKnownHostLine(targetLine)
}

// Dial exposes SSH jump-host tunneling to DB and Redis modules via Deps.DialSSH.
func (m *SSHModule) Dial(ctx context.Context, hostID, network, addr string) (net.Conn, error) {
	mgr, _, err := m.state()
	if err != nil {
		return nil, err
	}
	return mgr.Dial(ctx, hostID, network, addr)
}

// StartTunnel exposes loopback port-forward creation to peer modules (e.g. RemotesModule).
func (m *SSHModule) StartTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	mgr, _, err := m.state()
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	st, err := mgr.StartTunnel(id, hostID, localPort, remoteAddr)
	if err != nil {
		return ssh.TunnelStatus{}, wrapTOFU(err)
	}
	return st, nil
}

// StopTunnel closes an active port-forward tunnel by ID for peer modules.
func (m *SSHModule) StopTunnel(id string) error {
	mgr, _, err := m.state()
	if err != nil {
		return err
	}
	return mgr.StopTunnel(id)
}

// ListTunnels returns active port-forward tunnels for peer modules.
func (m *SSHModule) ListTunnels() []ssh.TunnelStatus {
	mgr, _, err := m.state()
	if err != nil {
		return nil
	}
	return mgr.ListTunnels()
}

func (m *SSHModule) ExportProfileSections() (map[string]any, error) {
	_, deps, err := m.state()
	if err != nil {
		return nil, err
	}
	hosts, err := deps.DB.ListSSHHosts()
	if err != nil {
		return nil, err
	}
	snips, err := deps.DB.ListSnippets()
	if err != nil {
		return nil, err
	}
	for i := range hosts {
		hosts[i].SecretRef = ""
	}
	return map[string]any{
		"sshHosts": hosts,
		"snippets": snips,
	}, nil
}

func (m *SSHModule) ImportProfileSections(sections map[string]json.RawMessage) error {
	_, deps, err := m.state()
	if err != nil {
		return err
	}
	if raw, ok := sections["sshHosts"]; ok && len(raw) > 0 {
		var hosts []store.SSHHost
		if err := json.Unmarshal(raw, &hosts); err != nil {
			return fmt.Errorf("decode sshHosts: %w", err)
		}
		for _, h := range hosts {
			h.SecretRef = ""
			if existing, found, gerr := deps.DB.GetSSHHost(h.ID); gerr == nil && found {
				h.SecretRef = existing.SecretRef
			}
			if err := deps.DB.SaveSSHHost(h); err != nil {
				return fmt.Errorf("import ssh host %q: %w", h.Label, err)
			}
		}
	}
	if raw, ok := sections["snippets"]; ok && len(raw) > 0 {
		var snips []store.Snippet
		if err := json.Unmarshal(raw, &snips); err != nil {
			return fmt.Errorf("decode snippets: %w", err)
		}
		for _, s := range snips {
			if err := deps.DB.SaveSnippet(s); err != nil {
				return fmt.Errorf("import snippet %q: %w", s.Name, err)
			}
		}
	}
	return nil
}

// SSHAPI exposes SSH, tunnel, SFTP, snippet, and SSH PTY RPC methods to Wails.
type SSHAPI struct {
	m *SSHModule
}

func (api *SSHAPI) ListSSHHosts() ([]store.SSHHost, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListSSHHosts()
}

func (api *SSHAPI) SaveSSHHost(h store.SSHHost, secret string) (store.SSHHost, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return store.SSHHost{}, err
	}
	var existingRef string
	if h.ID == "" {
		ref, err := store.NewSecretRef("ssh")
		if err != nil {
			return store.SSHHost{}, err
		}
		h.ID = ref
	} else if existing, ok, err := deps.DB.GetSSHHost(h.ID); err != nil {
		return store.SSHHost{}, err
	} else if ok {
		existingRef = existing.SecretRef
	}
	h.SecretRef = existingRef

	createdSecret := false
	if secret != "" {
		if h.SecretRef == "" {
			ref, err := store.NewSecretRef("sec")
			if err != nil {
				return store.SSHHost{}, err
			}
			h.SecretRef = ref
			createdSecret = true
		}
		if err := deps.Secrets.Set(h.SecretRef, secret); err != nil {
			return store.SSHHost{}, fmt.Errorf("store secret in OS keyring: %w", err)
		}
	}
	if err := deps.DB.SaveSSHHost(h); err != nil {
		if createdSecret {
			_ = deps.Secrets.Delete(h.SecretRef)
		}
		return store.SSHHost{}, err
	}
	_ = mgr.Disconnect(h.ID)
	deps.Log("ssh", "ok", fmt.Sprintf("saved SSH host %s (%s)", h.Label, h.Env))
	return h, nil
}

func (api *SSHAPI) DeleteSSHHost(id string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_ = mgr.Disconnect(id)
	if h, ok, err := deps.DB.GetSSHHost(id); err == nil && ok && h.SecretRef != "" {
		_ = deps.Secrets.Delete(h.SecretRef)
	}
	return deps.DB.DeleteSSHHost(id)
}

func (api *SSHAPI) TrustSSHHostKey(authorizedLine string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.TrustKnownHostsLine(authorizedLine)
}

func (api *SSHAPI) TrustSSHHostChallenge(challengeID string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.TrustHostChallenge(challengeID)
}

func wrapTOFU(err error) error {
	if err == nil {
		return nil
	}
	var unk *ssh.ErrHostKeyUnknown
	if errors.As(err, &unk) {
		return encodeTOFUError(unk)
	}
	return err
}

func looksDestructiveSSHCommand(cmd string) bool {
	lower := strings.ToLower(cmd)
	for _, pat := range []string{"rm -rf", "shutdown", "reboot", "mkfs", "dd if=", "drop database", "truncate table", "systemctl stop"} {
		if strings.Contains(lower, pat) {
			return true
		}
	}
	return false
}

func (api *SSHAPI) RunSSHCommand(hostID, command string) (ssh.CommandResult, error) {
	return api.RunSSHCommandChecked(hostID, command, false)
}

func (api *SSHAPI) RunSSHCommandChecked(hostID, command string, confirmProd bool) (ssh.CommandResult, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.CommandResult{}, err
	}
	if h, ok, gerr := deps.DB.GetSSHHost(hostID); gerr == nil && ok && strings.EqualFold(h.Env, "production") && !confirmProd {
		if looksDestructiveSSHCommand(command) {
			return ssh.CommandResult{}, fmt.Errorf("destructive command on production host %q requires explicit confirmation", h.Label)
		}
	}
	res, err := mgr.RunCommand(hostID, command)
	if err != nil {
		return ssh.CommandResult{}, wrapTOFU(err)
	}
	deps.Log("ssh", "info", fmt.Sprintf("ran command on %s (exit %d, %d ms)", hostID, res.ExitCode, res.DurationMs))
	return res, nil
}

func (api *SSHAPI) ImportSSHConfig() ([]store.SSHHost, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(home, ".ssh", "config")
	entries, err := ssh.ParseSSHConfigFile(cfgPath)
	if err != nil {
		return nil, err
	}
	existing, _ := deps.DB.ListSSHHosts()
	labelToID := make(map[string]string, len(existing)+len(entries))
	for _, h := range existing {
		labelToID[strings.ToLower(h.Label)] = h.ID
	}
	type pendingJump struct {
		idx       int
		proxyJump string
	}
	imported := make([]store.SSHHost, 0)
	var jumps []pendingJump
	for _, e := range entries {
		h := ssh.ToStoreSSHHost(e)
		if _, exists := labelToID[strings.ToLower(h.Label)]; exists {
			continue
		}
		id, ierr := store.NewSecretRef("ssh")
		if ierr != nil {
			return imported, ierr
		}
		h.ID = id
		if err := deps.DB.SaveSSHHost(h); err != nil {
			continue
		}
		labelToID[strings.ToLower(h.Label)] = h.ID
		if e.ProxyJump != "" {
			jumps = append(jumps, pendingJump{idx: len(imported), proxyJump: e.ProxyJump})
		}
		imported = append(imported, h)
	}
	// Resolve ProxyJump aliases against existing and newly imported hosts.
	for _, pj := range jumps {
		jumpID := ssh.ResolveProxyJumpHostID(pj.proxyJump, labelToID)
		if jumpID == "" || jumpID == imported[pj.idx].ID {
			continue
		}
		imported[pj.idx].JumpHostID = jumpID
		_ = deps.DB.SaveSSHHost(imported[pj.idx])
	}
	deps.Log("ssh", "ok", fmt.Sprintf("imported %d SSH hosts from ~/.ssh/config", len(imported)))
	return imported, nil
}

func (api *SSHAPI) StartSSHTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	st, err := mgr.StartTunnel(id, hostID, localPort, remoteAddr)
	if err != nil {
		return ssh.TunnelStatus{}, wrapTOFU(err)
	}
	deps.Log("ssh", "ok", fmt.Sprintf("tunnel %s -> %s", st.LocalAddr, remoteAddr))
	return st, nil
}

func (api *SSHAPI) StartRemoteSSHTunnel(id, hostID string, remotePort int, localAddr string) (ssh.TunnelStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	st, err := mgr.StartRemoteTunnel(id, hostID, remotePort, localAddr)
	if err != nil {
		return ssh.TunnelStatus{}, wrapTOFU(err)
	}
	deps.Log("ssh", "ok", fmt.Sprintf("reverse tunnel %s -> %s", st.RemoteAddr, localAddr))
	return st, nil
}

func (api *SSHAPI) StartSOCKSTunnel(id, hostID string, localPort int) (ssh.TunnelStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	st, err := mgr.StartSOCKSTunnel(id, hostID, localPort)
	if err != nil {
		return ssh.TunnelStatus{}, wrapTOFU(err)
	}
	deps.Log("ssh", "ok", fmt.Sprintf("SOCKS5 proxy listening on %s", st.LocalAddr))
	return st, nil
}

func (api *SSHAPI) ListSavedTunnels() ([]SavedTunnel, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().Query(`SELECT id, label, host_id, kind, local_port, remote_port, remote_addr, local_addr, created_at FROM ssh_saved_tunnels ORDER BY label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]SavedTunnel, 0)
	for rows.Next() {
		var t SavedTunnel
		if err := rows.Scan(&t.ID, &t.Label, &t.HostID, &t.Kind, &t.LocalPort, &t.RemotePort, &t.RemoteAddr, &t.LocalAddr, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (api *SSHAPI) SaveTunnelProfile(t SavedTunnel) (SavedTunnel, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return SavedTunnel{}, err
	}
	if strings.TrimSpace(t.Label) == "" || strings.TrimSpace(t.HostID) == "" {
		return SavedTunnel{}, fmt.Errorf("tunnel label and hostId are required")
	}
	if t.ID == "" {
		t.ID, err = store.NewSecretRef("tun")
		if err != nil {
			return SavedTunnel{}, err
		}
	}
	if t.Kind == "" {
		t.Kind = "local"
	}
	if t.CreatedAt == "" {
		t.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	_, err = deps.DB.SQL().Exec(
		`INSERT INTO ssh_saved_tunnels (id, label, host_id, kind, local_port, remote_port, remote_addr, local_addr, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET label=excluded.label, host_id=excluded.host_id, kind=excluded.kind,
		 local_port=excluded.local_port, remote_port=excluded.remote_port, remote_addr=excluded.remote_addr, local_addr=excluded.local_addr`,
		t.ID, t.Label, t.HostID, t.Kind, t.LocalPort, t.RemotePort, t.RemoteAddr, t.LocalAddr, t.CreatedAt,
	)
	return t, err
}

func (api *SSHAPI) DeleteTunnelProfile(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM ssh_saved_tunnels WHERE id = ?`, id)
	return err
}

func (api *SSHAPI) StopSSHTunnel(id string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.StopTunnel(id)
}

func (api *SSHAPI) ListSSHTunnels() []ssh.TunnelStatus {
	mgr, _, err := api.m.state()
	if err != nil {
		return []ssh.TunnelStatus{}
	}
	return mgr.ListTunnels()
}

func (api *SSHAPI) SFTPList(hostID, dir string) ([]ssh.SFTPEntry, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	entries, err := mgr.SFTPList(hostID, dir)
	return entries, wrapTOFU(err)
}

func (api *SSHAPI) SFTPReadFile(hostID, path string) (string, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return "", err
	}
	data, err := mgr.SFTPReadFile(hostID, path)
	return data, wrapTOFU(err)
}

func (api *SSHAPI) SFTPWriteFile(hostID, path, content string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPWriteFile(hostID, path, content))
}

func (api *SSHAPI) SFTPMkdir(hostID, dir string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPMkdir(hostID, dir))
}

func (api *SSHAPI) SFTPRename(hostID, oldPath, newPath string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPRename(hostID, oldPath, newPath))
}

func (api *SSHAPI) SFTPDelete(hostID, path string, isDir bool) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPDelete(hostID, path, isDir))
}

func (api *SSHAPI) SFTPChmod(hostID, path string, mode uint32) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPChmod(hostID, path, mode))
}

func (api *SSHAPI) SFTPUploadFile(hostID, localPath, remotePath string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	cleanLocal, err := validateRegularFilePath("SFTP upload file", localPath)
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPUploadLocalFile(hostID, cleanLocal, remotePath))
}

func (api *SSHAPI) SFTPDownloadFile(hostID, remotePath, localPath string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	if strings.TrimSpace(localPath) == "" || isUNCOrDevicePath(localPath) {
		return fmt.Errorf("invalid download destination path")
	}
	cleanLocal := filepath.Clean(localPath)
	if err := rejectSymlink(filepath.Dir(cleanLocal)); err != nil {
		return err
	}
	if _, lerr := os.Lstat(cleanLocal); lerr == nil {
		if err := rejectSymlink(cleanLocal); err != nil {
			return err
		}
	}
	return wrapTOFU(mgr.SFTPDownloadToLocalFile(hostID, remotePath, cleanLocal))
}

func (api *SSHAPI) ListSnippets() ([]store.Snippet, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListSnippets()
}

func (api *SSHAPI) SaveSnippet(s store.Snippet) (store.Snippet, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.Snippet{}, err
	}
	if s.ID == "" {
		ref, err := store.NewSecretRef("snip")
		if err != nil {
			return store.Snippet{}, err
		}
		s.ID = ref
	}
	if err := deps.DB.SaveSnippet(s); err != nil {
		return store.Snippet{}, err
	}
	return s, nil
}

func (api *SSHAPI) DeleteSnippet(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	return deps.DB.DeleteSnippet(id)
}

func (api *SSHAPI) StartSSHPTY(sessionID, hostID string, cols, rows int) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	batch := newPTYBatchEmitter(func(chunk string) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("sshpty:data:"+sessionID, chunk)
		}
	})
	err = mgr.StartPTY(
		sessionID,
		hostID,
		cols,
		rows,
		batch.Push,
		func(exitErr error) {
			batch.Close()
			if deps.EventsEmit != nil {
				deps.EventsEmit("sshpty:exit:"+sessionID, map[string]any{"err": errString(exitErr)})
			}
		},
	)
	if err != nil {
		batch.Close()
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			return encodeTOFUError(unk)
		}
		return err
	}
	return nil
}

func (api *SSHAPI) WriteSSHPTY(sessionID, data string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.WritePTY(sessionID, data)
}

func (api *SSHAPI) ResizeSSHPTY(sessionID string, cols, rows int) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.ResizePTY(sessionID, cols, rows)
}

func (api *SSHAPI) CloseSSHPTY(sessionID string) {
	if mgr, _, err := api.m.state(); err == nil {
		mgr.ClosePTY(sessionID)
	}
}
