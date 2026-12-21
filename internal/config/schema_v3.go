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

const errConfigV1Unsupported = "config schemaVersion 1 is no longer supported in v3.0.0; upgrade through v2.5.x first"

type configFileV3 struct {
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
	Daemon         DaemonConfig        `json:"daemon"`
	Remotes        RemotesConfig       `json:"remotes"`
	Proxy          ProxyConfig         `json:"proxy"`
}

func toConfigFileV3(cfg Config) configFileV3 {
	c := cfg.Clone()
	ver := c.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	if c.Keybindings == nil {
		c.Keybindings = map[string]string{}
	}
	return configFileV3{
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
		Daemon:  c.Daemon,
		Remotes: c.Remotes,
		Proxy:   c.Proxy,
	}
}

func fromConfigFileV3(v3 configFileV3) Config {
	return Config{
		SchemaVersion:        v3.SchemaVersion,
		Theme:                v3.UI.Theme,
		AccentOverride:       v3.UI.AccentOverride,
		Density:              v3.UI.Density,
		FontSize:             v3.UI.FontSize,
		TranslucentBackdrop:  v3.UI.TranslucentBackdrop,
		WWWRoots:             v3.Network.WWWRoots,
		TLD:                  v3.Network.TLD,
		BindAddress:          v3.Network.BindAddress,
		WebServer:            v3.Network.WebServer,
		DNSEnabled:           v3.Network.DNSEnabled,
		DNSPort:              v3.Network.DNSPort,
		RuntimeDir:           v3.Runtimes.RuntimeDir,
		ActivePHP:            v3.Runtimes.ActivePHP,
		DefaultEditor:        v3.Runtimes.DefaultEditor,
		CustomEditors:        v3.Runtimes.CustomEditors,
		Profiles:             v3.Runtimes.Profiles,
		BackupDir:            v3.BackupsAndLogs.BackupDir,
		BackupRetention:      v3.BackupsAndLogs.BackupRetention,
		BackupSchedule:       v3.BackupsAndLogs.BackupSchedule,
		LogRotateMaxMB:       v3.BackupsAndLogs.LogRotateMaxMB,
		LogRotateKeep:        v3.BackupsAndLogs.LogRotateKeep,
		LaunchAtStartup:      v3.Desktop.LaunchAtStartup,
		StartMinimized:       v3.Desktop.StartMinimized,
		AutoStartServices:    v3.Desktop.AutoStartServices,
		AutoStartTray:        v3.Desktop.AutoStartTray,
		MinimizeToTray:       v3.Desktop.MinimizeToTray,
		NotificationsEnabled: v3.Desktop.NotificationsEnabled,
		AutoCheckUpdates:     v3.Desktop.AutoCheckUpdates,
		GlobalHotkey:         v3.Desktop.GlobalHotkey,
		SafeModeDefault:      v3.Safety.SafeModeDefault,
		MCPEnabled:           v3.MCP.Enabled,
		EnabledModules:       v3.Modules.EnabledModules,
		DisabledModules:      v3.Modules.DisabledModules,
		Keybindings:          v3.Overrides.Keybindings,
		Hooks:                v3.Overrides.Hooks,
		ServicePorts:         v3.Overrides.ServicePorts,
		ServiceBinaries:      v3.Overrides.ServiceBinaries,
		SiteNodeVersions:     v3.Overrides.SiteNodeVersions,
		Daemon:               v3.Daemon,
		Remotes:              v3.Remotes,
		Proxy:                v3.Proxy,
	}
}

func marshalConfigV3(cfg Config) ([]byte, error) {
	v3 := toConfigFileV3(cfg)
	data, err := json.MarshalIndent(v3, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV3(data []byte, p Paths) (Config, error) {
	v3 := toConfigFileV3(Defaults(p))
	if err := json.Unmarshal(data, &v3); err != nil {
		return Config{}, fmt.Errorf("parse config v3: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v3 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v3.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV3(v3), nil
}

func backupV2Config(configFile string, data []byte) error {
	dir := filepath.Dir(configFile)
	base := filepath.Join(dir, "config.v2")
	raw := fsutil.UniqueBackupPath(base)
	suffix := strings.TrimPrefix(raw, base+".bak-")
	cand := filepath.Join(dir, fmt.Sprintf("config.v2.%s.bak.json", suffix))
	if _, err := os.Stat(cand); !errors.Is(err, os.ErrNotExist) {
		found := false
		for i := 1; i < 1000; i++ {
			alt := filepath.Join(dir, fmt.Sprintf("config.v2.%s-%d.bak.json", suffix, i))
			if _, statErr := os.Stat(alt); errors.Is(statErr, os.ErrNotExist) {
				cand = alt
				found = true
				break
			}
		}
		if !found {
			cand = filepath.Join(dir, fmt.Sprintf("config.v2.%s-%d.bak.json", suffix, time.Now().UnixNano()))
		}
	}
	return fsutil.WriteAtomicTemp(dir, "config-v2-bak-*.tmp", cand, data, 0o600)
}
