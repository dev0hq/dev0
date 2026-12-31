package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SettingsModule is the required shell settings and profile export/import module.
type SettingsModule struct {
	mu   sync.RWMutex
	deps Deps
	api  *ProfilesAPI
}

// NewSettingsModule constructs the required Settings module.
func NewSettingsModule() *SettingsModule {
	m := &SettingsModule{}
	m.api = &ProfilesAPI{m: m}
	return m
}

func (m *SettingsModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "settings",
		Label:          "Settings",
		Description:    "Theme, density, modules, config.json, services.d manifests, directories",
		Icon:           "settings",
		Order:          999,
		DefaultEnabled: true,
		PinnedBottom:   true,
		Required:       true,
	}
}

func (m *SettingsModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.mu.Unlock()
	return nil
}

func (m *SettingsModule) Close() error { return nil }

func (m *SettingsModule) Service() application.Service { return application.NewService(m.api) }

func (m *SettingsModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "doctor",
			Summary: "Run stack diagnostics and report JSON findings (--fail-on-err, --strict)",
			Run: func(args []string) (any, error) {
				var failOnErr, strict bool
				for _, raw := range args {
					switch strings.TrimSpace(raw) {
					case "--fail-on-err":
						failOnErr = true
					case "--strict":
						strict = true
					default:
						return nil, fmt.Errorf("unknown doctor flag %q (supported: --fail-on-err, --strict)", raw)
					}
				}
				deps := m.state()
				rep := (&RuntimeAPI{deps: func() Deps { return deps }}).RunDoctor()
				var errCount, warnCount int
				for _, c := range rep.Checks {
					switch c.Status {
					case "err":
						errCount++
					case "warn":
						warnCount++
					}
				}
				if failOnErr && errCount > 0 {
					return rep, fmt.Errorf("doctor reported %d error check(s)", errCount)
				}
				if strict && (errCount > 0 || warnCount > 0) {
					return rep, fmt.Errorf("doctor strict check failed: %d error(s), %d warning(s)", errCount, warnCount)
				}
				return rep, nil
			},
		},
		{
			Name:    "profiles",
			Summary: "Export secret-free profile JSON: profiles export",
			Run: func(args []string) (any, error) {
				raw, err := m.api.ExportProfile()
				if err != nil {
					return nil, err
				}
				var parsed any
				if json.Unmarshal([]byte(raw), &parsed) == nil {
					return parsed, nil
				}
				return map[string]any{"profile": raw}, nil
			},
		},
	}
}

func (m *SettingsModule) state() Deps {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.deps
}

// ProfilesAPI manages stack profiles and secret-free profile bundles delegated to active modules.
type ProfilesAPI struct {
	m *SettingsModule
}

func (api *ProfilesAPI) SaveStackProfile(profile config.StackProfile) (config.Config, error) {
	deps := api.m.state()
	name := strings.TrimSpace(profile.Name)
	if name == "" {
		return config.Config{}, fmt.Errorf("profile name required")
	}
	profile.Name = name
	next := deps.Config()
	filtered := make([]config.StackProfile, 0, len(next.Profiles)+1)
	for _, p := range next.Profiles {
		if !strings.EqualFold(p.Name, name) {
			filtered = append(filtered, p)
		}
	}
	next.Profiles = append(filtered, profile)
	saved, err := deps.SaveConfig(next)
	if err == nil {
		deps.Log("profiles", "ok", fmt.Sprintf("saved profile %q", name))
	}
	return saved, err
}

func (api *ProfilesAPI) DeleteStackProfile(name string) (config.Config, error) {
	deps := api.m.state()
	next := deps.Config()
	filtered := make([]config.StackProfile, 0, len(next.Profiles))
	for _, p := range next.Profiles {
		if !strings.EqualFold(p.Name, name) {
			filtered = append(filtered, p)
		}
	}
	next.Profiles = filtered
	return deps.SaveConfig(next)
}

func (api *ProfilesAPI) ApplyStackProfile(name string) (config.Config, error) {
	deps := api.m.state()
	cfg := deps.Config()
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
	if ws := strings.ToLower(strings.TrimSpace(target.WebServer)); ws == "nginx" || ws == "caddy" || ws == "apache" || ws == "native" {
		cfg.Proxy.Engine = ws
	}
	if len(target.ServicePorts) > 0 {
		if cfg.ServicePorts == nil {
			cfg.ServicePorts = make(map[string]int, len(target.ServicePorts))
		}
		for k, v := range target.ServicePorts {
			if v >= 1 && v <= 65535 {
				cfg.ServicePorts[k] = v
			}
		}
	}
	saved, err := deps.SaveConfig(cfg)
	if err != nil {
		return config.Config{}, err
	}
	if target.ActivePHP != "" && deps.SwitchActivePHP != nil {
		_ = deps.SwitchActivePHP(target.ActivePHP)
	}
	deps.Log("profiles", "ok", fmt.Sprintf("applied profile %q", target.Name))
	return saved, nil
}

// ExportProfile returns a secret-free JSON snapshot aggregating all active profile contributors.
func (api *ProfilesAPI) ExportProfile() (string, error) {
	deps := api.m.state()
	sections, err := deps.Host.ExportProfileSections()
	if err != nil {
		return "", err
	}
	payload := map[string]any{
		"version": AppVersion,
		"config":  deps.Config(),
	}
	for k, v := range sections {
		payload[k] = v
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

const maxPlainProfileBytes = 4 << 20 // 4 MiB

func applyProfileBundle(deps Deps, sections map[string]json.RawMessage) (config.Config, error) {
	// Normalize legacy plain-export key "connections" -> "dbConns".
	if _, hasDBConns := sections["dbConns"]; !hasDBConns {
		if legacy, hasLegacy := sections["connections"]; hasLegacy && len(legacy) > 0 {
			sections["dbConns"] = legacy
		}
	}
	var cfg config.Config
	if rawCfg, ok := sections["config"]; ok && len(rawCfg) > 0 {
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			return config.Config{}, fmt.Errorf("invalid bundle config: %w", err)
		}
	}
	current := deps.Config()
	cfg.LaunchAtStartup = current.LaunchAtStartup
	cfg.CustomEditors = current.CustomEditors
	cfg.Hooks = current.Hooks
	cfg.BackupDir = current.BackupDir
	cfg.RuntimeDir = current.RuntimeDir
	saved, err := deps.SaveConfig(cfg)
	if err != nil {
		return config.Config{}, err
	}
	delete(sections, "config")
	delete(sections, "version")
	delete(sections, "connections")
	if err := deps.Host.ImportProfileSections(sections); err != nil {
		return config.Config{}, err
	}
	return saved, nil
}

// ImportProfile restores a secret-free JSON profile bundle while preserving local sensitive settings.
func (api *ProfilesAPI) ImportProfile(rawJSON string) (config.Config, error) {
	if len(rawJSON) > maxPlainProfileBytes {
		return config.Config{}, fmt.Errorf("profile exceeds %d MiB limit", maxPlainProfileBytes>>20)
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &sections); err != nil {
		return config.Config{}, fmt.Errorf("invalid profile JSON: %w", err)
	}
	deps := api.m.state()
	saved, err := applyProfileBundle(deps, sections)
	if err != nil {
		return config.Config{}, err
	}
	deps.Log("profile", "ok", "imported profile bundle (preserved local startup, editor, hook, and path settings)")
	return saved, nil
}

func (api *ProfilesAPI) ExportEncryptedProfile(passphrase string) (string, error) {
	deps := api.m.state()
	sections, err := deps.Host.ExportProfileSections()
	if err != nil {
		return "", err
	}
	bundle := map[string]any{
		"config": deps.Config(),
	}
	for k, v := range sections {
		bundle[k] = v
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

func (api *ProfilesAPI) ImportEncryptedProfile(blob, passphrase string) (config.Config, error) {
	deps := api.m.state()
	plain, err := config.DecryptProfile([]byte(strings.TrimSpace(blob)), passphrase)
	if err != nil {
		return config.Config{}, err
	}
	var sections map[string]json.RawMessage
	if err := json.Unmarshal(plain, &sections); err != nil {
		return config.Config{}, fmt.Errorf("invalid decrypted bundle: %w", err)
	}
	saved, err := applyProfileBundle(deps, sections)
	if err != nil {
		return config.Config{}, err
	}
	deps.Log("profile", "ok", "imported encrypted profile bundle (preserved local startup, editor, hook, and path settings)")
	return saved, nil
}
