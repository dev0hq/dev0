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
	return fmt.Errorf("config schemaVersion %d is no longer supported in v7.0.x; upgrade via v6.x first", displayVer)
}

type configUIV4 struct {
	Theme               ThemeMode `json:"theme"`
	AccentOverride      string    `json:"accentOverride,omitempty"`
	Density             Density   `json:"density"`
	FontSize            int       `json:"fontSize"`
	TranslucentBackdrop bool      `json:"translucentBackdrop"`
}

// configNetworkV4 consolidates network.webServer into proxy.engine in schemaVersion 4.
type configNetworkV4 struct {
	WWWRoots    []string `json:"wwwRoots"`
	TLD         string   `json:"tld"`
	BindAddress string   `json:"bindAddress"`
	DNSEnabled  bool     `json:"dnsEnabled"`
	DNSPort     int      `json:"dnsPort,omitempty"`
}

type configRuntimesV4 struct {
	RuntimeDir    string         `json:"runtimeDir"`
	ActivePHP     string         `json:"activePhp,omitempty"`
	DefaultEditor string         `json:"defaultEditor,omitempty"`
	CustomEditors []EditorConfig `json:"customEditors,omitempty"`
	Profiles      []StackProfile `json:"profiles,omitempty"`
}

type configBackupsLogsV4 struct {
	BackupDir       string `json:"backupDir"`
	BackupRetention int    `json:"backupRetention"`
	BackupSchedule  string `json:"backupSchedule,omitempty"`
	LogRotateMaxMB  int    `json:"logRotateMaxMb,omitempty"`
	LogRotateKeep   int    `json:"logRotateKeep,omitempty"`
}

type configDesktopV4 struct {
	LaunchAtStartup      bool   `json:"launchAtStartup"`
	StartMinimized       bool   `json:"startMinimized"`
	AutoStartServices    bool   `json:"autoStartServices"`
	AutoStartTray        bool   `json:"autoStartTray"`
	MinimizeToTray       bool   `json:"minimizeToTray"`
	NotificationsEnabled bool   `json:"notificationsEnabled"`
	AutoCheckUpdates     bool   `json:"autoCheckUpdates"`
	GlobalHotkey         string `json:"globalHotkey,omitempty"`
}

type configSafetyV4 struct {
	SafeModeDefault bool `json:"safeModeDefault"`
}

type configModulesV4 struct {
	EnabledModules  []string `json:"enabledModules"`
	DisabledModules []string `json:"disabledModules"`
}

type configOverridesV4 struct {
	Keybindings      map[string]string `json:"keybindings"`
	Hooks            map[string]string `json:"hooks,omitempty"`
	ServicePorts     map[string]int    `json:"servicePorts,omitempty"`
	ServiceBinaries  map[string]string `json:"serviceBinaries,omitempty"`
	SiteNodeVersions map[string]string `json:"siteNodeVersions,omitempty"`
}

type configFileV4 struct {
	SchemaVersion  int                 `json:"schemaVersion"`
	UI             configUIV4          `json:"ui"`
	Network        configNetworkV4     `json:"network"`
	Runtimes       configRuntimesV4    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsV4 `json:"backupsAndLogs"`
	Desktop        configDesktopV4     `json:"desktop"`
	Safety         configSafetyV4      `json:"safety"`
	MCP            MCPConfig           `json:"mcp"`
	Modules        configModulesV4     `json:"modules"`
	Overrides      configOverridesV4   `json:"overrides"`
	Daemon         DaemonConfig        `json:"daemon"`
	Remotes        RemotesConfig       `json:"remotes"`
	Proxy          ProxyConfig         `json:"proxy"`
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

func toConfigFileV4(cfg Config) configFileV4 {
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
	return configFileV4{
		SchemaVersion: ver,
		UI: configUIV4{
			Theme:               c.Theme,
			AccentOverride:      c.AccentOverride,
			Density:             c.Density,
			FontSize:            c.FontSize,
			TranslucentBackdrop: c.TranslucentBackdrop,
		},
		Network: configNetworkV4{
			WWWRoots:    c.WWWRoots,
			TLD:         c.TLD,
			BindAddress: c.BindAddress,
			DNSEnabled:  c.DNSEnabled,
			DNSPort:     c.DNSPort,
		},
		Runtimes: configRuntimesV4{
			RuntimeDir:    c.RuntimeDir,
			ActivePHP:     c.ActivePHP,
			DefaultEditor: c.DefaultEditor,
			CustomEditors: c.CustomEditors,
			Profiles:      c.Profiles,
		},
		BackupsAndLogs: configBackupsLogsV4{
			BackupDir:       c.BackupDir,
			BackupRetention: c.BackupRetention,
			BackupSchedule:  c.BackupSchedule,
			LogRotateMaxMB:  c.LogRotateMaxMB,
			LogRotateKeep:   c.LogRotateKeep,
		},
		Desktop: configDesktopV4{
			LaunchAtStartup:      c.LaunchAtStartup,
			StartMinimized:       c.StartMinimized,
			AutoStartServices:    c.AutoStartServices,
			AutoStartTray:        c.AutoStartTray,
			MinimizeToTray:       c.MinimizeToTray,
			NotificationsEnabled: c.NotificationsEnabled,
			AutoCheckUpdates:     c.AutoCheckUpdates,
			GlobalHotkey:         c.GlobalHotkey,
		},
		Safety: configSafetyV4{
			SafeModeDefault: c.SafeModeDefault,
		},
		MCP: mcpCfg,
		Modules: configModulesV4{
			EnabledModules:  c.EnabledModules,
			DisabledModules: c.DisabledModules,
		},
		Overrides: configOverridesV4{
			Keybindings:      c.Keybindings,
			Hooks:            c.Hooks,
			ServicePorts:     c.ServicePorts,
			ServiceBinaries:  c.ServiceBinaries,
			SiteNodeVersions: c.SiteNodeVersions,
		},
		Daemon:  c.Daemon,
		Remotes: c.Remotes,
		Proxy:   c.Proxy,
	}
}

func fromConfigFileV4(v4 configFileV4) Config {
	return Config{
		SchemaVersion:        v4.SchemaVersion,
		Theme:                v4.UI.Theme,
		AccentOverride:       v4.UI.AccentOverride,
		Density:              v4.UI.Density,
		FontSize:             v4.UI.FontSize,
		TranslucentBackdrop:  v4.UI.TranslucentBackdrop,
		WWWRoots:             v4.Network.WWWRoots,
		TLD:                  v4.Network.TLD,
		BindAddress:          v4.Network.BindAddress,
		WebServer:            v4.Proxy.Engine,
		DNSEnabled:           v4.Network.DNSEnabled,
		DNSPort:              v4.Network.DNSPort,
		RuntimeDir:           v4.Runtimes.RuntimeDir,
		ActivePHP:            v4.Runtimes.ActivePHP,
		DefaultEditor:        v4.Runtimes.DefaultEditor,
		CustomEditors:        v4.Runtimes.CustomEditors,
		Profiles:             v4.Runtimes.Profiles,
		BackupDir:            v4.BackupsAndLogs.BackupDir,
		BackupRetention:      v4.BackupsAndLogs.BackupRetention,
		BackupSchedule:       v4.BackupsAndLogs.BackupSchedule,
		LogRotateMaxMB:       v4.BackupsAndLogs.LogRotateMaxMB,
		LogRotateKeep:        v4.BackupsAndLogs.LogRotateKeep,
		LaunchAtStartup:      v4.Desktop.LaunchAtStartup,
		StartMinimized:       v4.Desktop.StartMinimized,
		AutoStartServices:    v4.Desktop.AutoStartServices,
		AutoStartTray:        v4.Desktop.AutoStartTray,
		MinimizeToTray:       v4.Desktop.MinimizeToTray,
		NotificationsEnabled: v4.Desktop.NotificationsEnabled,
		AutoCheckUpdates:     v4.Desktop.AutoCheckUpdates,
		GlobalHotkey:         v4.Desktop.GlobalHotkey,
		SafeModeDefault:      v4.Safety.SafeModeDefault,
		MCPEnabled:           v4.MCP.Enabled,
		MCP:                  v4.MCP,
		EnabledModules:       v4.Modules.EnabledModules,
		DisabledModules:      v4.Modules.DisabledModules,
		Keybindings:          v4.Overrides.Keybindings,
		Hooks:                v4.Overrides.Hooks,
		ServicePorts:         v4.Overrides.ServicePorts,
		ServiceBinaries:      v4.Overrides.ServiceBinaries,
		SiteNodeVersions:     v4.Overrides.SiteNodeVersions,
		Daemon:               v4.Daemon,
		Remotes:              v4.Remotes,
		Proxy:                v4.Proxy,
	}
}

func marshalConfigV4(cfg Config) ([]byte, error) {
	v4 := toConfigFileV4(cfg)
	data, err := json.MarshalIndent(v4, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV4(data []byte, p Paths) (Config, error) {
	v4 := toConfigFileV4(Defaults(p))
	if err := json.Unmarshal(data, &v4); err != nil {
		return Config{}, fmt.Errorf("parse config v4: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v4 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v4.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV4(v4), nil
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
	if version < 3 {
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
		cfg, err = decodeConfigV6(data, p)
	case 5:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV5(data, p)
	case 4:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV4(data, p)
	default:
		report.NeedsMigrate = true
		cfg, err = decodeConfigV3(data, p)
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
