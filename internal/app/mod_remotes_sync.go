package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

var _ ProfileSection = (*RemotesModule)(nil)

// RemoteSyncResult summarizes workspace .dev0.json v3 remote block imports.
// Every newly synced or updated devbox always lands untrusted until explicitly approved.
type RemoteSyncResult struct {
	Synced  []remote.Devbox `json:"synced"`
	Skipped []string        `json:"skipped"`
	Errors  []string        `json:"errors"`
}

// ProfileKey identifies the Remotes section inside exported/imported profiles.
func (m *RemotesModule) ProfileKey() string { return "remoteDevboxes" }

// ExportProfile exports secret-free remote devbox specifications.
// Trust approvals are intentionally excluded so imported devboxes require local SHA-256 approval.
func (m *RemotesModule) ExportProfile() (any, error) {
	return m.api.ListRemotes()
}

// ImportProfile imports remote devbox specifications without touching trusted_remotes.
// Newly imported or modified devboxes remain fail-closed untrusted until explicitly approved.
func (m *RemotesModule) ImportProfile(raw json.RawMessage) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var boxes []remote.Devbox
	if err := json.Unmarshal(raw, &boxes); err != nil {
		return fmt.Errorf("decode remoteDevboxes: %w", err)
	}
	for _, box := range boxes {
		if _, err := m.api.SaveRemote(box); err != nil {
			return fmt.Errorf("import remote devbox %q: %w", box.ID, err)
		}
	}
	return nil
}

func slugifyRemoteID(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	lastDash := false
	for i := 0; i < len(lower); i++ {
		c := lower[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func matchSSHHostForWorkspaceRemote(hosts []store.SSHHost, r *config.WorkspaceRemoteV3) (store.SSHHost, bool) {
	if r == nil || len(hosts) == 0 {
		return store.SSHHost{}, false
	}
	wantDevbox := strings.TrimSpace(r.Devbox)
	wantHost := strings.TrimSpace(r.Host)
	for _, h := range hosts {
		if wantDevbox != "" && (strings.EqualFold(h.ID, wantDevbox) || strings.EqualFold(h.Label, wantDevbox)) {
			return h, true
		}
		if wantHost != "" && (strings.EqualFold(h.Host, wantHost) || strings.EqualFold(h.Label, wantHost)) {
			return h, true
		}
	}
	return store.SSHHost{}, false
}

// SyncWorkspaceRemotes scans either a single projectDir (when non-empty) or all discovered
// workspace directories for `.dev0.json` v3 `remote` blocks and upserts them into Remotes.
// Imported devboxes NEVER receive automatic trust approval; changing any canonical field
// also invalidates prior SHA-256 trust until re-approved by the user.
func (api *RemotesAPI) SyncWorkspaceRemotes(projectDir string) (RemoteSyncResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return RemoteSyncResult{}, err
	}
	if _, err := requireRemotesDB(deps); err != nil {
		return RemoteSyncResult{}, err
	}

	var dirs []string
	if clean := strings.TrimSpace(projectDir); clean != "" {
		dirs = []string{filepath.Clean(clean)}
	} else if deps.ListSites != nil {
		for _, site := range deps.ListSites() {
			if strings.TrimSpace(site.Path) != "" {
				dirs = append(dirs, site.Path)
			}
		}
	}

	var sshHosts []store.SSHHost
	if deps.DB != nil {
		sshHosts, _ = deps.DB.ListSSHHosts()
	}

	res := RemoteSyncResult{
		Synced:  []remote.Devbox{},
		Skipped: []string{},
		Errors:  []string{},
	}
	for _, dir := range dirs {
		manifest, _, lerr := config.LoadWorkspaceManifest(dir)
		if lerr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(dir), lerr))
			continue
		}
		if manifest == nil || manifest.Remote == nil {
			continue
		}
		rem := manifest.Remote
		idSeed := strings.TrimSpace(rem.Devbox)
		if idSeed == "" {
			idSeed = strings.TrimSpace(manifest.Name)
		}
		if idSeed == "" {
			idSeed = filepath.Base(dir)
		}
		id := slugifyRemoteID(idSeed)
		if id == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: could not derive valid devbox id", filepath.Base(dir)))
			continue
		}

		matchedSSH, hasSSH := matchSSHHostForWorkspaceRemote(sshHosts, rem)
		existing, loadErr := loadRemoteDevbox(deps, id)
		isUpdate := loadErr == nil

		candidate := remote.Devbox{
			ID:         id,
			Name:       strings.TrimSpace(rem.Devbox),
			Host:       strings.TrimSpace(rem.Host),
			Port:       22,
			User:       "dev",
			Env:        "dev",
			Supervisor: remote.SupervisorSystemd,
			Services:   []string{},
			Tunnels:    []remote.TunnelSpec{},
		}
		if isUpdate {
			candidate = existing
			if h := strings.TrimSpace(rem.Host); h != "" {
				candidate.Host = h
			}
		} else {
			if candidate.Name == "" {
				if strings.TrimSpace(manifest.Name) != "" {
					candidate.Name = strings.TrimSpace(manifest.Name)
				} else {
					candidate.Name = id
				}
			}
			if hasSSH {
				if candidate.Host == "" {
					candidate.Host = matchedSSH.Host
				}
				if matchedSSH.Port > 0 {
					candidate.Port = matchedSSH.Port
				}
				if strings.TrimSpace(matchedSSH.Username) != "" {
					candidate.User = strings.TrimSpace(matchedSSH.Username)
				}
				candidate.SSHHostID = matchedSSH.ID
				if strings.TrimSpace(matchedSSH.Env) != "" {
					candidate.Env = matchedSSH.Env
				}
			}
		}
		if candidate.SSHHostID == "" && hasSSH {
			candidate.SSHHostID = matchedSSH.ID
		}
		if candidate.Host == "" {
			res.Skipped = append(res.Skipped, fmt.Sprintf("%s (missing remote.host)", id))
			continue
		}

		norm, verr := remote.NormalizeDevbox(candidate)
		if verr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, verr))
			continue
		}

		if isUpdate {
			oldSha, _ := remote.SpecSHA256(existing)
			newSha, _ := remote.SpecSHA256(norm)
			if oldSha != "" && oldSha == newSha && existing.SSHHostID == norm.SSHHostID && existing.Name == norm.Name {
				res.Skipped = append(res.Skipped, id)
				continue
			}
			// Canonical spec or binding changed: ensure trust is revoked so user must re-approve.
			_ = api.m.trustStore(deps).Revoke(id)
		}

		norm.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		saved, serr := api.SaveRemote(norm)
		if serr != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, serr))
			continue
		}
		res.Synced = append(res.Synced, saved)
	}
	if len(res.Synced) > 0 {
		api.m.logEvent(deps, "ok", fmt.Sprintf("synced %d remote devbox(es) from workspace manifests (untrusted until approved)", len(res.Synced)))
	}
	return res, nil
}
