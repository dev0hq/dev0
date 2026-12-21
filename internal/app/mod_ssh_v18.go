package app

import (
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/ssh"
)

// SFTPReadText reads a remote regular text file (max 2 MiB) for inline CodeMirror editing.
func (api *SSHAPI) SFTPReadText(hostID, remotePath string) (ssh.SFTPTextFile, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return ssh.SFTPTextFile{}, err
	}
	return mgr.SFTPReadText(hostID, remotePath)
}

// SFTPWriteText writes remote text atomically with mtime conflict detection and production guard.
func (api *SSHAPI) SFTPWriteText(hostID, remotePath, content string, expectedModTime int64, confirmProd bool) (int64, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	if h, ok, herr := deps.DB.GetSSHHost(hostID); herr == nil && ok {
		if strings.EqualFold(h.Env, "production") && !confirmProd {
			return 0, fmt.Errorf("editing files on production host %q requires explicit confirmation", h.Label)
		}
	}
	mtime, err := mgr.SFTPWriteTextAtomic(hostID, remotePath, content, expectedModTime)
	if err == nil {
		deps.Log("sftp", "ok", fmt.Sprintf("saved remote file %s", remotePath))
	}
	return mtime, err
}

// GenerateSSHKey generates a new OpenSSH Ed25519 keypair in ~/.ssh/.
func (api *SSHAPI) GenerateSSHKey(name, passphrase, comment string) (ssh.GeneratedKeyInfo, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return ssh.GeneratedKeyInfo{}, err
	}
	info, err := ssh.GenerateEd25519Key("", name, passphrase, comment)
	if err == nil {
		deps.Log("ssh", "ok", fmt.Sprintf("generated Ed25519 key %s (%s)", info.Name, info.Fingerprint))
	}
	return info, err
}

// RunMultiHostSnippet runs a command across multiple SSH hosts concurrently, enforcing confirmProd if any host is production.
func (api *SSHAPI) RunMultiHostSnippet(hostIDs []string, command string, confirmProd bool) ([]ssh.MultiHostResult, error) {
	mgr, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("command is required")
	}
	if len(hostIDs) == 0 {
		return nil, fmt.Errorf("select at least one host")
	}
	labels := make(map[string]string, len(hostIDs))
	var prodNames []string
	for _, hid := range hostIDs {
		h, ok, herr := deps.DB.GetSSHHost(hid)
		if herr != nil || !ok {
			labels[hid] = hid
			continue
		}
		labels[hid] = h.Label
		if strings.EqualFold(h.Env, "production") {
			prodNames = append(prodNames, h.Label)
		}
	}
	if len(prodNames) > 0 && !confirmProd {
		return nil, fmt.Errorf("running snippet on production host(s) (%s) requires explicit confirmation", strings.Join(prodNames, ", "))
	}
	results := mgr.RunMultiHostSnippet(hostIDs, labels, command)
	deps.Log("ssh", "info", fmt.Sprintf("ran multi-host snippet across %d host(s)", len(results)))
	return results, nil
}

// ListSSHConfigHosts returns a read-only preview of concrete hosts from ~/.ssh/config.
func (api *SSHAPI) ListSSHConfigHosts() ([]ssh.SSHConfigHost, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	return ssh.LoadUserSSHConfig()
}
