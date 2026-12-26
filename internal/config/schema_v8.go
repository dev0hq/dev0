package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func errConfigLegacyUnsupported(version int) error {
	displayVer := version
	if displayVer <= 0 {
		displayVer = 1
	}
	return fmt.Errorf("config schemaVersion %d is no longer supported in v9.0.x; upgrade via v8.x first", displayVer)
}

type configUISection struct {
	Theme               ThemeMode `json:"theme"`
	AccentOverride      string    `json:"accentOverride,omitempty"`
	Density             Density   `json:"density"`
	FontSize            int       `json:"fontSize"`
	TranslucentBackdrop bool      `json:"translucentBackdrop"`
}

type configNetworkSection struct {
	WWWRoots    []string `json:"wwwRoots"`
	TLD         string   `json:"tld"`
	BindAddress string   `json:"bindAddress"`
	DNSEnabled  bool     `json:"dnsEnabled"`
	DNSPort     int      `json:"dnsPort,omitempty"`
}

type configRuntimesSection struct {
	RuntimeDir    string         `json:"runtimeDir"`
	ActivePHP     string         `json:"activePhp,omitempty"`
	DefaultEditor string         `json:"defaultEditor,omitempty"`
	CustomEditors []EditorConfig `json:"customEditors,omitempty"`
	Profiles      []StackProfile `json:"profiles,omitempty"`
}

type configBackupsLogsSection struct {
	BackupDir       string `json:"backupDir"`
	BackupRetention int    `json:"backupRetention"`
	BackupSchedule  string `json:"backupSchedule,omitempty"`
	LogRotateMaxMB  int    `json:"logRotateMaxMb,omitempty"`
	LogRotateKeep   int    `json:"logRotateKeep,omitempty"`
}

type configDesktopSection struct {
	LaunchAtStartup      bool   `json:"launchAtStartup"`
	StartMinimized       bool   `json:"startMinimized"`
	AutoStartServices    bool   `json:"autoStartServices"`
	AutoStartTray        bool   `json:"autoStartTray"`
	MinimizeToTray       bool   `json:"minimizeToTray"`
	NotificationsEnabled bool   `json:"notificationsEnabled"`
	AutoCheckUpdates     bool   `json:"autoCheckUpdates"`
	UpdateChannel        string `json:"updateChannel,omitempty"`
	GlobalHotkey         string `json:"globalHotkey,omitempty"`
}

type configSafetySection struct {
	SafeModeDefault bool `json:"safeModeDefault"`
}

type configModulesSection struct {
	EnabledModules  []string `json:"enabledModules"`
	DisabledModules []string `json:"disabledModules"`
}

type configOverridesSection struct {
	Keybindings      map[string]string `json:"keybindings"`
	Hooks            map[string]string `json:"hooks,omitempty"`
	ServicePorts     map[string]int    `json:"servicePorts,omitempty"`
	ServiceBinaries  map[string]string `json:"serviceBinaries,omitempty"`
	SiteNodeVersions map[string]string `json:"siteNodeVersions,omitempty"`
}

// ValidationReport describes the outcome of validating config.json without modifying disk.
type ValidationReport struct {
	Valid         bool                `json:"valid"`
	Path          string              `json:"path"`
	SchemaVersion int                 `json:"schemaVersion"`
	NeedsMigrate  bool                `json:"needsMigrate,omitempty"`
	Deprecations  []DeprecationNotice `json:"deprecations,omitempty"`
	Error         string              `json:"error,omitempty"`
}

type configFileV8 struct {
	SchemaVersion  int                      `json:"schemaVersion"`
	UI             configUISection          `json:"ui"`
	Network        configNetworkSection     `json:"network"`
	Runtimes       configRuntimesSection    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsSection `json:"backupsAndLogs"`
	Desktop        configDesktopSection     `json:"desktop"`
	Safety         configSafetySection      `json:"safety"`
	MCP            MCPConfig                `json:"mcp"`
	Modules        configModulesSection     `json:"modules"`
	Overrides      configOverridesSection   `json:"overrides"`
	Daemon         DaemonConfig             `json:"daemon"`
	Remotes        RemotesConfig            `json:"remotes"`
	Proxy          ProxyConfig              `json:"proxy"`
	WindowSync     WindowSyncConfig         `json:"windowSync"`
	ActiveOverlay  string                   `json:"activeOverlay,omitempty"`
	Worktrees      WorktreesConfig          `json:"worktrees"`
}

func toConfigFileV8(cfg Config) configFileV8 {
	c := cfg.Clone()
	ver := c.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	if c.Keybindings == nil {
		c.Keybindings = map[string]string{}
	}
	mcpCfg := c.MCP
	if mcpCfg.Mode == "" {
		mcpCfg.Mode = "read-only"
	}
	ch := c.UpdateChannel
	if ch == "" {
		ch = UpdateChannelStable
	}
	return configFileV8{
		SchemaVersion: ver,
		UI: configUISection{
			Theme:               c.Theme,
			AccentOverride:      c.AccentOverride,
			Density:             c.Density,
			FontSize:            c.FontSize,
			TranslucentBackdrop: c.TranslucentBackdrop,
		},
		Network: configNetworkSection{
			WWWRoots:    c.WWWRoots,
			TLD:         c.TLD,
			BindAddress: c.BindAddress,
			DNSEnabled:  c.DNSEnabled,
			DNSPort:     c.DNSPort,
		},
		Runtimes: configRuntimesSection{
			RuntimeDir:    c.RuntimeDir,
			ActivePHP:     c.ActivePHP,
			DefaultEditor: c.DefaultEditor,
			CustomEditors: c.CustomEditors,
			Profiles:      c.Profiles,
		},
		BackupsAndLogs: configBackupsLogsSection{
			BackupDir:       c.BackupDir,
			BackupRetention: c.BackupRetention,
			BackupSchedule:  c.BackupSchedule,
			LogRotateMaxMB:  c.LogRotateMaxMB,
			LogRotateKeep:   c.LogRotateKeep,
		},
		Desktop: configDesktopSection{
			LaunchAtStartup:      c.LaunchAtStartup,
			StartMinimized:       c.StartMinimized,
			AutoStartServices:    c.AutoStartServices,
			AutoStartTray:        c.AutoStartTray,
			MinimizeToTray:       c.MinimizeToTray,
			NotificationsEnabled: c.NotificationsEnabled,
			AutoCheckUpdates:     c.AutoCheckUpdates,
			UpdateChannel:        ch,
			GlobalHotkey:         c.GlobalHotkey,
		},
		Safety: configSafetySection{
			SafeModeDefault: c.SafeModeDefault,
		},
		MCP: mcpCfg,
		Modules: configModulesSection{
			EnabledModules:  c.EnabledModules,
			DisabledModules: c.DisabledModules,
		},
		Overrides: configOverridesSection{
			Keybindings:      c.Keybindings,
			Hooks:            c.Hooks,
			ServicePorts:     c.ServicePorts,
			ServiceBinaries:  c.ServiceBinaries,
			SiteNodeVersions: c.SiteNodeVersions,
		},
		Daemon:        c.Daemon,
		Remotes:       c.Remotes,
		Proxy:         c.Proxy,
		WindowSync:    c.WindowSync,
		ActiveOverlay: strings.TrimSpace(c.ActiveOverlay),
		Worktrees:     c.Worktrees,
	}
}

func fromConfigFileV8(v8 configFileV8) Config {
	return Config{
		SchemaVersion:        v8.SchemaVersion,
		Theme:                v8.UI.Theme,
		AccentOverride:       v8.UI.AccentOverride,
		Density:              v8.UI.Density,
		FontSize:             v8.UI.FontSize,
		TranslucentBackdrop:  v8.UI.TranslucentBackdrop,
		WWWRoots:             v8.Network.WWWRoots,
		TLD:                  v8.Network.TLD,
		BindAddress:          v8.Network.BindAddress,
		DNSEnabled:           v8.Network.DNSEnabled,
		DNSPort:              v8.Network.DNSPort,
		RuntimeDir:           v8.Runtimes.RuntimeDir,
		ActivePHP:            v8.Runtimes.ActivePHP,
		DefaultEditor:        v8.Runtimes.DefaultEditor,
		CustomEditors:        v8.Runtimes.CustomEditors,
		Profiles:             v8.Runtimes.Profiles,
		BackupDir:            v8.BackupsAndLogs.BackupDir,
		BackupRetention:      v8.BackupsAndLogs.BackupRetention,
		BackupSchedule:       v8.BackupsAndLogs.BackupSchedule,
		LogRotateMaxMB:       v8.BackupsAndLogs.LogRotateMaxMB,
		LogRotateKeep:        v8.BackupsAndLogs.LogRotateKeep,
		LaunchAtStartup:      v8.Desktop.LaunchAtStartup,
		StartMinimized:       v8.Desktop.StartMinimized,
		AutoStartServices:    v8.Desktop.AutoStartServices,
		AutoStartTray:        v8.Desktop.AutoStartTray,
		MinimizeToTray:       v8.Desktop.MinimizeToTray,
		NotificationsEnabled: v8.Desktop.NotificationsEnabled,
		AutoCheckUpdates:     v8.Desktop.AutoCheckUpdates,
		UpdateChannel:        v8.Desktop.UpdateChannel,
		GlobalHotkey:         v8.Desktop.GlobalHotkey,
		SafeModeDefault:      v8.Safety.SafeModeDefault,
		MCP:                  v8.MCP,
		EnabledModules:       v8.Modules.EnabledModules,
		DisabledModules:      v8.Modules.DisabledModules,
		Keybindings:          v8.Overrides.Keybindings,
		Hooks:                v8.Overrides.Hooks,
		ServicePorts:         v8.Overrides.ServicePorts,
		ServiceBinaries:      v8.Overrides.ServiceBinaries,
		SiteNodeVersions:     v8.Overrides.SiteNodeVersions,
		Daemon:               v8.Daemon,
		Remotes:              v8.Remotes,
		Proxy:                v8.Proxy,
		WindowSync:           v8.WindowSync,
		ActiveOverlay:        strings.TrimSpace(v8.ActiveOverlay),
		Worktrees:            v8.Worktrees,
	}
}

func marshalConfigV8(cfg Config) ([]byte, error) {
	v8 := toConfigFileV8(cfg)
	v8.SchemaVersion = CurrentSchemaVersion
	data, err := json.MarshalIndent(v8, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v8: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV8(data []byte, p Paths) (Config, error) {
	v8 := toConfigFileV8(Defaults(p))
	if err := json.Unmarshal(data, &v8); err != nil {
		return Config{}, fmt.Errorf("parse config v8: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v8 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v8.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV8(v8), nil
}

// migrateConfigToV8 losslessly upgrades schemaVersion 5, 6, or 7 config JSON bytes to v8
// while preserving proxy.engine, mcp.enabled, explicit false booleans, and safe opt-in defaults
// for newly introduced v8 fields (daemon.ownDataPlane=false).
// Versions below 5 are rejected with an explicit upgrade-via-v8.x error.
func migrateConfigToV8(data []byte, version int, p Paths) (Config, error) {
	if version < 5 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	def := Defaults(p)
	var (
		cfg Config
		err error
	)
	switch version {
	case 7:
		cfg, err = decodeConfigV7(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Daemon.OwnDataPlane = false
	case 6:
		cfg, err = decodeConfigV6(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Daemon.OwnMCP = false
		cfg.Daemon.OwnPTY = false
		cfg.Daemon.OwnDataPlane = false
	case 5:
		cfg, err = decodeConfigV5(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
		cfg.Daemon.OwnMCP = false
		cfg.Daemon.OwnPTY = false
		cfg.Daemon.OwnDataPlane = false
	default:
		return Config{}, fmt.Errorf("unsupported migration source schemaVersion %d", version)
	}
	cfg.SchemaVersion = CurrentSchemaVersion
	if cfg.UpdateChannel == "" {
		cfg.UpdateChannel = def.UpdateChannel
	}
	return Normalize(cfg, p), nil
}

func validateConfigV8(cfg Config) error {
	return validateConfigV7(cfg)
}

func normalizeConfigV8(cfg *Config) {
	normalizeConfigV7(cfg)
}

func peekSchemaVersion(data []byte) (int, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return 0, fmt.Errorf("invalid json: %w", err)
	}
	if raw == nil {
		return 0, errors.New("config json must be an object")
	}
	verRaw, ok := raw["schemaVersion"]
	if !ok {
		return 0, nil
	}
	trimmed := strings.TrimSpace(string(verRaw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil
	}
	var version int
	if err := json.Unmarshal(verRaw, &version); err != nil {
		return 0, fmt.Errorf("invalid schemaVersion: %w", err)
	}
	return version, nil
}

func backupLegacyConfig(configFile string, version int, data []byte) error {
	dir := filepath.Dir(configFile)
	base := filepath.Join(dir, fmt.Sprintf("config.v%d", version))
	raw := fsutil.UniqueBackupPath(base)
	suffix := strings.TrimPrefix(raw, base+".bak-")
	cand := filepath.Join(dir, fmt.Sprintf("config.v%d.%s.bak.json", version, suffix))
	if _, err := os.Stat(cand); !errors.Is(err, os.ErrNotExist) {
		found := false
		for i := 1; i < 1000; i++ {
			alt := filepath.Join(dir, fmt.Sprintf("config.v%d.%s-%d.bak.json", version, suffix, i))
			if _, statErr := os.Stat(alt); errors.Is(statErr, os.ErrNotExist) {
				cand = alt
				found = true
				break
			}
		}
		if !found {
			cand = filepath.Join(dir, fmt.Sprintf("config.v%d.%s-%d.bak.json", version, suffix, time.Now().UnixNano()))
		}
	}
	return fsutil.WriteAtomicTemp(dir, fmt.Sprintf("config-v%d-bak-*.tmp", version), cand, data, 0o600)
}

// ValidateFile checks JSON syntax, schemaVersion, and Validate(cfg) without modifying disk.
func ValidateFile(p Paths) (ValidationReport, error) {
	report := ValidationReport{Path: p.ConfigFile}
	data, err := fsutil.ReadFileCapped(p.ConfigFile, maxConfigFileBytes)
	if err != nil {
		report.Error = err.Error()
		return report, fmt.Errorf("read config %s: %w", p.ConfigFile, err)
	}
	version, err := peekSchemaVersion(data)
	if err != nil {
		report.Error = err.Error()
		return report, fmt.Errorf("parse config %s: %w", p.ConfigFile, err)
	}
	report.SchemaVersion = version
	if version > CurrentSchemaVersion {
		err = fmt.Errorf("unsupported config schemaVersion %d (max supported: %d)", version, CurrentSchemaVersion)
		report.Error = err.Error()
		return report, err
	}
	if version < 0 {
		err = fmt.Errorf("invalid config schemaVersion %d", version)
		report.Error = err.Error()
		return report, err
	}
	if version < 5 {
		err = errConfigLegacyUnsupported(version)
		report.Error = err.Error()
		return report, err
	}
	if notices, nErr := CheckConfigDeprecations(data); nErr == nil && len(notices) > 0 {
		report.Deprecations = notices
	}
	var cfg Config
	switch version {
	case CurrentSchemaVersion:
		cfg, err = decodeConfigV8(data, p)
	case 7:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV7(data, p)
	case 6:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV6(data, p)
	default:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV5(data, p)
	}
	if err != nil {
		report.Error = err.Error()
		return report, fmt.Errorf("parse config %s: %w", p.ConfigFile, err)
	}
	if err := Validate(cfg); err != nil {
		report.Error = err.Error()
		return report, err
	}
	report.Valid = true
	return report, nil
}
