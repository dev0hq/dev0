package app

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

// ProfileBundle is the encrypted export/import payload for dev0 settings and metadata.
type ProfileBundle struct {
	Config   config.Config        `json:"config"`
	SSHHosts []store.SSHHost      `json:"sshHosts"`
	DBConns  []store.DBConnection `json:"dbConns"`
	Snippets []store.Snippet      `json:"snippets"`
}

func (a *App) SaveStackProfile(profile config.StackProfile) (config.Config, error) {
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		return config.Config{}, fmt.Errorf("profile name required")
	}
	profile.Name = name
	next := a.getConfig()
	filtered := make([]config.StackProfile, 0, len(next.Profiles)+1)
	for _, p := range next.Profiles {
		if !strings.EqualFold(p.Name, name) {
			filtered = append(filtered, p)
		}
	}
	next.Profiles = append(filtered, profile)
	saved, err := a.SaveConfig(next)
	if err == nil {
		a.logBuf.Append("profiles", "ok", fmt.Sprintf("saved profile %q", name))
	}
	return saved, err
}

func (a *App) DeleteStackProfile(name string) (config.Config, error) {
	next := a.getConfig()
	filtered := make([]config.StackProfile, 0, len(next.Profiles))
	for _, p := range next.Profiles {
		if !strings.EqualFold(p.Name, name) {
			filtered = append(filtered, p)
		}
	}
	next.Profiles = filtered
	return a.SaveConfig(next)
}

func (a *App) ApplyStackProfile(name string) (config.Config, error) {
	cfg := a.getConfig()
	var target config.StackProfile
	found := false
	for _, p := range cfg.Profiles {
		if strings.EqualFold(p.Name, name) {
			target = p
			found = true
			break
		}
	}
	if !found {
		return config.Config{}, fmt.Errorf("profile %q not found", name)
	}
	if target.ActivePHP != "" {
		cfg.ActivePHP = target.ActivePHP
	}
	if target.DefaultEditor != "" {
		cfg.DefaultEditor = target.DefaultEditor
	}
	saved, err := a.SaveConfig(cfg)
	if err != nil {
		return config.Config{}, err
	}
	if target.ActivePHP != "" {
		clean := strings.TrimSpace(target.ActivePHP)
		for _, v := range a.ListPHPVersions() {
			if v.Version == clean && v.CGIExe != "" {
				if err := a.svcMgr.SetBinaryOverride("php", v.CGIExe); err == nil {
					a.logBuf.Append("php", "ok", fmt.Sprintf("switched global PHP to %s (%s)", v.Version, v.Source))
				}
				break
			}
		}
	}
	a.logBuf.Append("profiles", "ok", fmt.Sprintf("applied profile %q", target.Name))
	return saved, nil
}

// ExportProfile returns a secret-free JSON snapshot of settings, hosts, connections, and snippets.
func (a *App) ExportProfile() (string, error) {
	hosts, _ := a.db.ListSSHHosts()
	conns, _ := a.db.ListDBConnections()
	snips, _ := a.db.ListSnippets()
	for i := range hosts {
		hosts[i].SecretRef = ""
	}
	for i := range conns {
		conns[i].SecretRef = ""
	}
	data, err := json.MarshalIndent(map[string]any{
		"version":     AppVersion,
		"config":      a.getConfig(),
		"sshHosts":    hosts,
		"connections": conns,
		"snippets":    snips,
	}, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (a *App) ExportEncryptedProfile(passphrase string) (string, error) {
	hosts, err := a.db.ListSSHHosts()
	if err != nil {
		return "", err
	}
	conns, err := a.db.ListDBConnections()
	if err != nil {
		return "", err
	}
	snips, err := a.db.ListSnippets()
	if err != nil {
		return "", err
	}
	for i := range hosts {
		hosts[i].SecretRef = ""
	}
	for i := range conns {
		conns[i].SecretRef = ""
	}
	bundle := ProfileBundle{
		Config:   a.getConfig(),
		SSHHosts: hosts,
		DBConns:  conns,
		Snippets: snips,
	}
	raw, err := json.Marshal(bundle)
	if err != nil {
		return "", err
	}
	enc, err := config.EncryptProfile(raw, passphrase)
	if err != nil {
		return "", err
	}
	return string(enc), nil
}

func (a *App) ImportEncryptedProfile(blob, passphrase string) (config.Config, error) {
	plain, err := config.DecryptProfile([]byte(strings.TrimSpace(blob)), passphrase)
	if err != nil {
		return config.Config{}, err
	}
	var bundle ProfileBundle
	if err := json.Unmarshal(plain, &bundle); err != nil {
		return config.Config{}, fmt.Errorf("invalid decrypted bundle: %w", err)
	}
	current := a.getConfig()
	bundle.Config.LaunchAtStartup = current.LaunchAtStartup
	bundle.Config.CustomEditors = current.CustomEditors
	bundle.Config.Hooks = current.Hooks
	bundle.Config.BackupDir = current.BackupDir
	bundle.Config.RuntimeDir = current.RuntimeDir
	saved, err := a.SaveConfig(bundle.Config)
	if err != nil {
		return config.Config{}, err
	}
	for _, h := range bundle.SSHHosts {
		h.SecretRef = ""
		if existing, ok, gerr := a.db.GetSSHHost(h.ID); gerr == nil && ok {
			h.SecretRef = existing.SecretRef
		}
		_ = a.db.SaveSSHHost(h)
	}
	for _, c := range bundle.DBConns {
		c.SecretRef = ""
		if existing, ok, gerr := a.db.GetDBConnection(c.ID); gerr == nil && ok {
			c.SecretRef = existing.SecretRef
		}
		_ = a.db.SaveDBConnection(c)
	}
	for _, s := range bundle.Snippets {
		_ = a.db.SaveSnippet(s)
	}
	a.logBuf.Append("profile", "ok", "imported encrypted profile bundle (preserved local startup, editor, hook, and path settings)")
	return saved, nil
}
