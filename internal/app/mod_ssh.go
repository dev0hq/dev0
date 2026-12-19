package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"sync"

	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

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
			return store.SSHHost{}, fmt.Errorf("store secret in Credential Manager: %w", err)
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

func (api *SSHAPI) RunSSHCommand(hostID, command string) (ssh.CommandResult, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.CommandResult{}, err
	}
	res, err := mgr.RunCommand(hostID, command)
	if err != nil {
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			return ssh.CommandResult{}, encodeTOFUError(unk)
		}
		return ssh.CommandResult{}, err
	}
	deps.Log("ssh", "info", fmt.Sprintf("ran command on %s (exit %d, %d ms)", hostID, res.ExitCode, res.DurationMs))
	return res, nil
}

func (api *SSHAPI) StartSSHTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return ssh.TunnelStatus{}, err
	}
	st, err := mgr.StartTunnel(id, hostID, localPort, remoteAddr)
	if err == nil {
		deps.Log("ssh", "ok", fmt.Sprintf("tunnel %s -> %s", st.LocalAddr, remoteAddr))
	}
	return st, err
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
	return mgr.SFTPList(hostID, dir)
}

func (api *SSHAPI) SFTPReadFile(hostID, path string) (string, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return "", err
	}
	return mgr.SFTPReadFile(hostID, path)
}

func (api *SSHAPI) SFTPWriteFile(hostID, path, content string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.SFTPWriteFile(hostID, path, content)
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
