package app

import (
	"errors"
	"fmt"

	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

func (a *App) ListSSHHosts() ([]store.SSHHost, error) { return a.db.ListSSHHosts() }

func (a *App) SaveSSHHost(h store.SSHHost, secret string) (store.SSHHost, error) {
	var existingRef string
	if h.ID == "" {
		ref, err := store.NewSecretRef("ssh")
		if err != nil {
			return store.SSHHost{}, err
		}
		h.ID = ref
	} else if existing, ok, err := a.db.GetSSHHost(h.ID); err != nil {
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
		if err := a.secrets.Set(h.SecretRef, secret); err != nil {
			return store.SSHHost{}, fmt.Errorf("store secret in Credential Manager: %w", err)
		}
	}
	if err := a.db.SaveSSHHost(h); err != nil {
		if createdSecret {
			_ = a.secrets.Delete(h.SecretRef)
		}
		return store.SSHHost{}, err
	}
	_ = a.sshMgr.Disconnect(h.ID)
	a.logBuf.Append("ssh", "ok", fmt.Sprintf("saved SSH host %s (%s)", h.Label, h.Env))
	return h, nil
}

func (a *App) DeleteSSHHost(id string) error {
	_ = a.sshMgr.Disconnect(id)
	if hosts, err := a.db.ListSSHHosts(); err == nil {
		for _, h := range hosts {
			if h.ID == id && h.SecretRef != "" {
				_ = a.secrets.Delete(h.SecretRef)
				break
			}
		}
	}
	return a.db.DeleteSSHHost(id)
}

func (a *App) TrustSSHHostKey(authorizedLine string) error {
	return a.sshMgr.TrustKnownHostsLine(authorizedLine)
}

func (a *App) TrustSSHHostChallenge(challengeID string) error {
	return a.sshMgr.TrustHostChallenge(challengeID)
}

func (a *App) RunSSHCommand(hostID, command string) (ssh.CommandResult, error) {
	res, err := a.sshMgr.RunCommand(hostID, command)
	if err != nil {
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			return ssh.CommandResult{}, encodeTOFUError(unk)
		}
		return ssh.CommandResult{}, err
	}
	a.logBuf.Append("ssh", "info", fmt.Sprintf("ran command on %s (exit %d, %d ms)", hostID, res.ExitCode, res.DurationMs))
	return res, nil
}

func (a *App) StartSSHTunnel(id, hostID string, localPort int, remoteAddr string) (ssh.TunnelStatus, error) {
	st, err := a.sshMgr.StartTunnel(id, hostID, localPort, remoteAddr)
	if err == nil {
		a.logBuf.Append("ssh", "ok", fmt.Sprintf("tunnel %s -> %s", st.LocalAddr, remoteAddr))
	}
	return st, err
}

func (a *App) StopSSHTunnel(id string) error      { return a.sshMgr.StopTunnel(id) }
func (a *App) ListSSHTunnels() []ssh.TunnelStatus { return a.sshMgr.ListTunnels() }

func (a *App) SFTPList(hostID, dir string) ([]ssh.SFTPEntry, error) {
	return a.sshMgr.SFTPList(hostID, dir)
}

func (a *App) SFTPReadFile(hostID, path string) (string, error) {
	return a.sshMgr.SFTPReadFile(hostID, path)
}

func (a *App) SFTPWriteFile(hostID, path, content string) error {
	return a.sshMgr.SFTPWriteFile(hostID, path, content)
}

func (a *App) ListSnippets() ([]store.Snippet, error) { return a.db.ListSnippets() }

func (a *App) SaveSnippet(s store.Snippet) (store.Snippet, error) {
	if s.ID == "" {
		ref, err := store.NewSecretRef("snip")
		if err != nil {
			return store.Snippet{}, err
		}
		s.ID = ref
	}
	if err := a.db.SaveSnippet(s); err != nil {
		return store.Snippet{}, err
	}
	return s, nil
}

func (a *App) DeleteSnippet(id string) error { return a.db.DeleteSnippet(id) }
