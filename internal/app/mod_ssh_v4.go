package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

// SSHHostOptions stores v4 per-host transport options (allowlisted SHA-pinned ProxyCommand and FIDO2 key type).
type SSHHostOptions struct {
	HostID             string `json:"hostId"`
	ProxyCommand       string `json:"proxyCommand,omitempty"`
	ProxyCommandSHA256 string `json:"proxyCommandSha256,omitempty"`
	ProxyTemplate      string `json:"proxyTemplate,omitempty"`
	KeyType            string `json:"keyType,omitempty"`
	UpdatedAt          string `json:"updatedAt,omitempty"`
}

func loadSSHHostOptions(db *store.DB, hostID string) (SSHHostOptions, error) {
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" || db == nil || db.SQL() == nil {
		return SSHHostOptions{HostID: cleanID}, nil
	}
	var opts SSHHostOptions
	err := db.SQL().QueryRowContext(context.Background(),
		`SELECT host_id, proxy_command, proxy_command_sha256, key_type, updated_at FROM ssh_host_options WHERE host_id = ?`,
		cleanID,
	).Scan(&opts.HostID, &opts.ProxyCommand, &opts.ProxyCommandSHA256, &opts.KeyType, &opts.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SSHHostOptions{HostID: cleanID}, nil
	}
	if err != nil {
		// Table may not exist yet in unit tests that skip Migrations; treat gracefully.
		if strings.Contains(strings.ToLower(err.Error()), "no such table") {
			return SSHHostOptions{HostID: cleanID}, nil
		}
		return SSHHostOptions{}, err
	}
	if strings.TrimSpace(opts.ProxyCommand) != "" {
		if spec, verr := ssh.ValidateProxyCommand(opts.ProxyCommand); verr == nil {
			opts.ProxyTemplate = spec.Template
		}
	}
	return opts, nil
}

// HostFingerprint returns the pinned known_hosts SHA-256 fingerprint for host:port.
func (m *SSHModule) HostFingerprint(host string, port int) (string, error) {
	mgr, _, err := m.state()
	if err != nil {
		return "", err
	}
	return mgr.HostFingerprint(host, port)
}

func validateLocalSSHKeyPath(keyPath string) (string, error) {
	clean := strings.TrimSpace(keyPath)
	if clean == "" {
		return "", errors.New("SSH key path is required")
	}
	for i := 0; i < len(clean); i++ {
		if clean[i] < 0x20 || clean[i] == 0x7f {
			return "", errors.New("SSH key path contains control characters")
		}
	}
	if strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, `//`) || strings.HasPrefix(clean, `\??\`) {
		return "", errors.New("SSH key path cannot be a UNC or device path")
	}
	abs, err := filepath.Abs(filepath.Clean(clean))
	if err != nil {
		return "", fmt.Errorf("resolve SSH key path: %w", err)
	}
	if strings.HasPrefix(abs, `\\`) || strings.HasPrefix(abs, `//`) || strings.HasPrefix(abs, `\??\`) {
		return "", errors.New("SSH key path cannot be a UNC or device path")
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("stat SSH key path: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("SSH key path must be a regular file")
	}
	return abs, nil
}

// InspectSSHKey inspects a local public or private SSH key file, recognizing FIDO2 (sk-*) security keys.
func (api *SSHAPI) InspectSSHKey(keyPath string) (ssh.KeyInfo, error) {
	if _, _, err := api.m.state(); err != nil {
		return ssh.KeyInfo{}, err
	}
	validated, err := validateLocalSSHKeyPath(keyPath)
	if err != nil {
		return ssh.KeyInfo{}, err
	}
	return ssh.InspectKeyFile(validated)
}

// ValidateSSHProxyCommand validates an allowlisted ProxyCommand template and returns its canonical form and SHA-256 pin.
func (api *SSHAPI) ValidateSSHProxyCommand(command string) (ssh.ProxyCommandSpec, error) {
	if _, _, err := api.m.state(); err != nil {
		return ssh.ProxyCommandSpec{}, err
	}
	return ssh.ValidateProxyCommand(command)
}

// GetSSHHostOptions loads persisted v4 options (ProxyCommand pin, FIDO2 key type) for a saved SSH host.
func (api *SSHAPI) GetSSHHostOptions(hostID string) (SSHHostOptions, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return SSHHostOptions{}, err
	}
	return loadSSHHostOptions(deps.DB, hostID)
}

// SaveSSHHostOptions validates an optional allowlisted ProxyCommand, pins its SHA-256 digest,
// persists the host options, and disconnects any cached SSH session for that host.
func (api *SSHAPI) SaveSSHHostOptions(opts SSHHostOptions) (SSHHostOptions, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return SSHHostOptions{}, err
	}
	cleanID := strings.TrimSpace(opts.HostID)
	if cleanID == "" {
		return SSHHostOptions{}, errors.New("hostId is required")
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return SSHHostOptions{}, errors.New("database unavailable")
	}

	out := SSHHostOptions{
		HostID:    cleanID,
		KeyType:   strings.TrimSpace(opts.KeyType),
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if rawCmd := strings.TrimSpace(opts.ProxyCommand); rawCmd != "" {
		spec, verr := ssh.ValidateProxyCommand(rawCmd)
		if verr != nil {
			return SSHHostOptions{}, verr
		}
		out.ProxyCommand = spec.Canonical
		out.ProxyCommandSHA256 = spec.SHA256
		out.ProxyTemplate = spec.Template
	}
	if _, err := deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO ssh_host_options (host_id, proxy_command, proxy_command_sha256, key_type, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(host_id) DO UPDATE SET
		   proxy_command = excluded.proxy_command,
		   proxy_command_sha256 = excluded.proxy_command_sha256,
		   key_type = excluded.key_type,
		   updated_at = excluded.updated_at`,
		out.HostID, out.ProxyCommand, out.ProxyCommandSHA256, out.KeyType, out.UpdatedAt,
	); err != nil {
		return SSHHostOptions{}, fmt.Errorf("save ssh host options: %w", err)
	}
	_ = mgr.Disconnect(cleanID)
	if deps.Log != nil {
		deps.Log("ssh", "ok", fmt.Sprintf("updated SSH host options for %s", cleanID))
	}
	return out, nil
}
