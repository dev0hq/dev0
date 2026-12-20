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

type configFileV2 struct {
	SchemaVersion  int                 `json:"schemaVersion"`
	UI             configUIV2          `json:"ui"`
	Network        configNetworkV2     `json:"network"`
	Runtimes       configRuntimesV2    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsV2 `json:"backupsAndLogs"`
	Desktop        configDesktopV2     `json:"desktop"`
	Safety         configSafetyV2      `json:"safety"`
	MCP            configMCPV2         `json:"mcp"`
	Modules        configModulesV2     `json:"modules"`
	Overrides      configOverridesV2   `json:"overrides"`
}

type configUIV2 struct {
	Theme               ThemeMode `json:"theme"`
	AccentOverride      string    `json:"accentOverride,omitempty"`
	Density             Density   `json:"density"`
	FontSize            int       `json:"fontSize"`
	TranslucentBackdrop bool      `json:"translucentBackdrop"`
}

type configNetworkV2 struct {
	WWWRoots    []string `json:"wwwRoots"`
	TLD         string   `json:"tld"`
	BindAddress string   `json:"bindAddress"`
	WebServer   string   `json:"webServer,omitempty"`
	DNSEnabled  bool     `json:"dnsEnabled"`
	DNSPort     int      `json:"dnsPort,omitempty"`
}

type configRuntimesV2 struct {
	RuntimeDir    string         `json:"runtimeDir"`
	ActivePHP     string         `json:"activePhp,omitempty"`
	DefaultEditor string         `json:"defaultEditor,omitempty"`
	CustomEditors []EditorConfig `json:"customEditors,omitempty"`
	Profiles      []StackProfile `json:"profiles,omitempty"`
}

type configBackupsLogsV2 struct {
	BackupDir       string `json:"backupDir"`
	BackupRetention int    `json:"backupRetention"`
	BackupSchedule  string `json:"backupSchedule,omitempty"`
	LogRotateMaxMB  int    `json:"logRotateMaxMb,omitempty"`
	LogRotateKeep   int    `json:"logRotateKeep,omitempty"`
}

type configDesktopV2 struct {
	LaunchAtStartup      bool   `json:"launchAtStartup"`
	StartMinimized       bool   `json:"startMinimized"`
	AutoStartServices    bool   `json:"autoStartServices"`
	AutoStartTray        bool   `json:"autoStartTray"`
	MinimizeToTray       bool   `json:"minimizeToTray"`
	NotificationsEnabled bool   `json:"notificationsEnabled"`
	AutoCheckUpdates     bool   `json:"autoCheckUpdates"`
	GlobalHotkey         string `json:"globalHotkey,omitempty"`
}

type configSafetyV2 struct {
	SafeModeDefault bool `json:"safeModeDefault"`
}

type configMCPV2 struct {
	Enabled bool `json:"enabled"`
}

type configModulesV2 struct {
	EnabledModules  []string `json:"enabledModules"`
	DisabledModules []string `json:"disabledModules"`
}

type configOverridesV2 struct {
	Keybindings      map[string]string `json:"keybindings"`
	Hooks            map[string]string `json:"hooks,omitempty"`
	ServicePorts     map[string]int    `json:"servicePorts,omitempty"`
	ServiceBinaries  map[string]string `json:"serviceBinaries,omitempty"`
	SiteNodeVersions map[string]string `json:"siteNodeVersions,omitempty"`
}

// ValidationReport describes the outcome of validating config.json without modifying disk.
type ValidationReport struct {
	Valid         bool   `json:"valid"`
	Path          string `json:"path"`
	SchemaVersion int    `json:"schemaVersion"`
	NeedsMigrate  bool   `json:"needsMigrate,omitempty"`
	Error         string `json:"error,omitempty"`
}

func toConfigFileV2(cfg Config) configFileV2 {
	c := cfg.Clone()
	ver := c.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	if c.Keybindings == nil {
		c.Keybindings = map[string]string{}
	}
	return configFileV2{
		SchemaVersion: ver,
		UI: configUIV2{
			Theme:               c.Theme,
			AccentOverride:      c.AccentOverride,
			Density:             c.Density,
			FontSize:            c.FontSize,
			TranslucentBackdrop: c.TranslucentBackdrop,
		},
		Network: configNetworkV2{
			WWWRoots:    c.WWWRoots,
			TLD:         c.TLD,
			BindAddress: c.BindAddress,
			WebServer:   c.WebServer,
			DNSEnabled:  c.DNSEnabled,
			DNSPort:     c.DNSPort,
		},
		Runtimes: configRuntimesV2{
			RuntimeDir:    c.RuntimeDir,
			ActivePHP:     c.ActivePHP,
			DefaultEditor: c.DefaultEditor,
			CustomEditors: c.CustomEditors,
			Profiles:      c.Profiles,
		},
		BackupsAndLogs: configBackupsLogsV2{
			BackupDir:       c.BackupDir,
			BackupRetention: c.BackupRetention,
			BackupSchedule:  c.BackupSchedule,
			LogRotateMaxMB:  c.LogRotateMaxMB,
			LogRotateKeep:   c.LogRotateKeep,
		},
		Desktop: configDesktopV2{
			LaunchAtStartup:      c.LaunchAtStartup,
			StartMinimized:       c.StartMinimized,
			AutoStartServices:    c.AutoStartServices,
			AutoStartTray:        c.AutoStartTray,
			MinimizeToTray:       c.MinimizeToTray,
			NotificationsEnabled: c.NotificationsEnabled,
			AutoCheckUpdates:     c.AutoCheckUpdates,
			GlobalHotkey:         c.GlobalHotkey,
		},
		Safety: configSafetyV2{
			SafeModeDefault: c.SafeModeDefault,
		},
		MCP: configMCPV2{
			Enabled: c.MCPEnabled,
		},
		Modules: configModulesV2{
			EnabledModules:  c.EnabledModules,
			DisabledModules: c.DisabledModules,
		},
		Overrides: configOverridesV2{
			Keybindings:      c.Keybindings,
			Hooks:            c.Hooks,
			ServicePorts:     c.ServicePorts,
			ServiceBinaries:  c.ServiceBinaries,
			SiteNodeVersions: c.SiteNodeVersions,
		},
	}
}

func fromConfigFileV2(v2 configFileV2) Config {
	return Config{
		SchemaVersion:        v2.SchemaVersion,
		Theme:                v2.UI.Theme,
		AccentOverride:       v2.UI.AccentOverride,
		Density:              v2.UI.Density,
		FontSize:             v2.UI.FontSize,
		TranslucentBackdrop:  v2.UI.TranslucentBackdrop,
		WWWRoots:             v2.Network.WWWRoots,
		TLD:                  v2.Network.TLD,
		BindAddress:          v2.Network.BindAddress,
		WebServer:            v2.Network.WebServer,
		DNSEnabled:           v2.Network.DNSEnabled,
		DNSPort:              v2.Network.DNSPort,
		RuntimeDir:           v2.Runtimes.RuntimeDir,
		ActivePHP:            v2.Runtimes.ActivePHP,
		DefaultEditor:        v2.Runtimes.DefaultEditor,
		CustomEditors:        v2.Runtimes.CustomEditors,
		Profiles:             v2.Runtimes.Profiles,
		BackupDir:            v2.BackupsAndLogs.BackupDir,
		BackupRetention:      v2.BackupsAndLogs.BackupRetention,
		BackupSchedule:       v2.BackupsAndLogs.BackupSchedule,
		LogRotateMaxMB:       v2.BackupsAndLogs.LogRotateMaxMB,
		LogRotateKeep:        v2.BackupsAndLogs.LogRotateKeep,
		LaunchAtStartup:      v2.Desktop.LaunchAtStartup,
		StartMinimized:       v2.Desktop.StartMinimized,
		AutoStartServices:    v2.Desktop.AutoStartServices,
		AutoStartTray:        v2.Desktop.AutoStartTray,
		MinimizeToTray:       v2.Desktop.MinimizeToTray,
		NotificationsEnabled: v2.Desktop.NotificationsEnabled,
		AutoCheckUpdates:     v2.Desktop.AutoCheckUpdates,
		GlobalHotkey:         v2.Desktop.GlobalHotkey,
		SafeModeDefault:      v2.Safety.SafeModeDefault,
		MCPEnabled:           v2.MCP.Enabled,
		EnabledModules:       v2.Modules.EnabledModules,
		DisabledModules:      v2.Modules.DisabledModules,
		Keybindings:          v2.Overrides.Keybindings,
		Hooks:                v2.Overrides.Hooks,
		ServicePorts:         v2.Overrides.ServicePorts,
		ServiceBinaries:      v2.Overrides.ServiceBinaries,
		SiteNodeVersions:     v2.Overrides.SiteNodeVersions,
	}
}

func marshalConfigV2(cfg Config) ([]byte, error) {
	v2 := toConfigFileV2(cfg)
	data, err := json.MarshalIndent(v2, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return append(data, '\n'), nil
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

func decodeConfigV1(data []byte, p Paths) (Config, error) {
	cfg := Defaults(p)
	var rawKeys map[string]json.RawMessage
	if err := json.Unmarshal(data, &rawKeys); err != nil {
		return Config{}, fmt.Errorf("parse config v1: %w", err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config v1: %w", err)
	}
	if kbRaw, hasKB := rawKeys["keybindings"]; hasKB {
		var kb map[string]string
		if err := json.Unmarshal(kbRaw, &kb); err != nil {
			return Config{}, fmt.Errorf("parse config v1 keybindings: %w", err)
		}
		if kb == nil {
			kb = map[string]string{}
		}
		cfg.Keybindings = kb
	}
	_, hasDisabled := rawKeys["disabledModules"]
	_, hasEnabled := rawKeys["enabledModules"]
	if !hasDisabled && hasEnabled && len(cfg.EnabledModules) > 0 {
		enabledSet := make(map[string]bool, len(cfg.EnabledModules))
		for _, id := range cfg.EnabledModules {
			enabledSet[strings.TrimSpace(strings.ToLower(id))] = true
		}
		migrated := make([]string, 0)
		for _, defID := range DefaultEnabledModules {
			if defID != "settings" && !enabledSet[defID] {
				migrated = append(migrated, defID)
			}
		}
		cfg.DisabledModules = migrated
	}
	return cfg, nil
}

func decodeConfigV2(data []byte, p Paths) (Config, error) {
	v2 := toConfigFileV2(Defaults(p))
	if err := json.Unmarshal(data, &v2); err != nil {
		return Config{}, fmt.Errorf("parse config v2: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v2 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v2.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV2(v2), nil
}

func backupV1Config(configFile string, data []byte) error {
	dir := filepath.Dir(configFile)
	base := filepath.Join(dir, "config.v1")
	raw := fsutil.UniqueBackupPath(base)
	suffix := strings.TrimPrefix(raw, base+".bak-")
	cand := filepath.Join(dir, fmt.Sprintf("config.v1.%s.bak.json", suffix))
	if _, err := os.Stat(cand); !errors.Is(err, os.ErrNotExist) {
		found := false
		for i := 1; i < 1000; i++ {
			alt := filepath.Join(dir, fmt.Sprintf("config.v1.%s-%d.bak.json", suffix, i))
			if _, statErr := os.Stat(alt); errors.Is(statErr, os.ErrNotExist) {
				cand = alt
				found = true
				break
			}
		}
		if !found {
			cand = filepath.Join(dir, fmt.Sprintf("config.v1.%s-%d.bak.json", suffix, time.Now().UnixNano()))
		}
	}
	return fsutil.WriteAtomicTemp(dir, "config-v1-bak-*.tmp", cand, data, 0o600)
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
	var cfg Config
	if version == CurrentSchemaVersion {
		cfg, err = decodeConfigV2(data, p)
	} else {
		report.NeedsMigrate = true
		cfg, err = decodeConfigV1(data, p)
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
