package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

type configNetworkV3 struct {
	WWWRoots    []string `json:"wwwRoots"`
	TLD         string   `json:"tld"`
	BindAddress string   `json:"bindAddress"`
	WebServer   string   `json:"webServer,omitempty"`
	DNSEnabled  bool     `json:"dnsEnabled"`
	DNSPort     int      `json:"dnsPort,omitempty"`
}

type configMCPV3 struct {
	Enabled bool   `json:"enabled"`
	Mode    string `json:"mode,omitempty"`
	Port    int    `json:"port,omitempty"`
}

type configFileV3 struct {
	SchemaVersion  int                 `json:"schemaVersion"`
	UI             configUIV4          `json:"ui"`
	Network        configNetworkV3     `json:"network"`
	Runtimes       configRuntimesV4    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsV4 `json:"backupsAndLogs"`
	Desktop        configDesktopV4     `json:"desktop"`
	Safety         configSafetyV4      `json:"safety"`
	MCP            configMCPV3         `json:"mcp"`
	Modules        configModulesV4     `json:"modules"`
	Overrides      configOverridesV4   `json:"overrides"`
	Daemon         DaemonConfig        `json:"daemon"`
	Remotes        RemotesConfig       `json:"remotes"`
	Proxy          ProxyConfig         `json:"proxy"`
}

func v3SeedDefaults(p Paths) configFileV3 {
	def := Defaults(p)
	// Preserve v3 baseline defaults (nginx proxy, daemon opt-in) when migrating partial v3 files
	// so existing users never get silently flipped to native proxy.
	def.SchemaVersion = 3
	def.WebServer = "nginx"
	def.Proxy.Engine = "nginx"
	def.Daemon.Enabled = false
	def.Daemon.AutoStart = false
	v4 := toConfigFileV4(def)
	return configFileV3{
		SchemaVersion: 3,
		UI:            v4.UI,
		Network: configNetworkV3{
			WWWRoots:    v4.Network.WWWRoots,
			TLD:         v4.Network.TLD,
			BindAddress: v4.Network.BindAddress,
			WebServer:   "nginx",
			DNSEnabled:  v4.Network.DNSEnabled,
			DNSPort:     v4.Network.DNSPort,
		},
		Runtimes:       v4.Runtimes,
		BackupsAndLogs: v4.BackupsAndLogs,
		Desktop:        v4.Desktop,
		Safety:         v4.Safety,
		MCP: configMCPV3{
			Enabled: false,
			Mode:    "read-only",
			Port:    0,
		},
		Modules:   v4.Modules,
		Overrides: v4.Overrides,
		Daemon:    v4.Daemon,
		Remotes:   v4.Remotes,
		Proxy:     v4.Proxy,
	}
}

func fromConfigFileV3(v3 configFileV3) Config {
	mcpCfg := MCPConfig{
		Enabled: v3.MCP.Enabled,
		Mode:    v3.MCP.Mode,
		Port:    v3.MCP.Port,
	}
	if strings.TrimSpace(mcpCfg.Mode) == "" {
		mcpCfg.Mode = "read-only"
	}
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
		MCPEnabled:           mcpCfg.Enabled,
		MCP:                  mcpCfg,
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

func decodeConfigV3(data []byte, p Paths) (Config, error) {
	v3 := v3SeedDefaults(p)
	if err := json.Unmarshal(data, &v3); err != nil {
		return Config{}, fmt.Errorf("parse config v3: %w", err)
	}
	var rawSections struct {
		Network   map[string]json.RawMessage `json:"network"`
		Proxy     map[string]json.RawMessage `json:"proxy"`
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil {
		if rawSections.Overrides != nil {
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
		// If the v3 file explicitly set network.webServer without setting proxy.engine,
		// promote network.webServer into proxy.engine so user choice is preserved losslessly.
		_, hasProxyEngine := rawSections.Proxy["engine"]
		_, hasNetWebServer := rawSections.Network["webServer"]
		if !hasProxyEngine && hasNetWebServer {
			if ws := strings.ToLower(strings.TrimSpace(v3.Network.WebServer)); ws != "" {
				v3.Proxy.Engine = ws
			}
		}
	}
	return fromConfigFileV3(v3), nil
}
