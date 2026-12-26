package config

import (
	"encoding/json"
	"fmt"
)

type configDesktopV7 struct {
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

type configFileV7 struct {
	SchemaVersion  int                 `json:"schemaVersion"`
	UI             configUIV4          `json:"ui"`
	Network        configNetworkV4     `json:"network"`
	Runtimes       configRuntimesV4    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsV4 `json:"backupsAndLogs"`
	Desktop        configDesktopV7     `json:"desktop"`
	Safety         configSafetyV4      `json:"safety"`
	MCP            MCPConfig           `json:"mcp"`
	Modules        configModulesV4     `json:"modules"`
	Overrides      configOverridesV4   `json:"overrides"`
	Daemon         DaemonConfig        `json:"daemon"`
	Remotes        RemotesConfig       `json:"remotes"`
	Proxy          ProxyConfig         `json:"proxy"`
	WindowSync     WindowSyncConfig    `json:"windowSync"`
	ActiveOverlay  string              `json:"activeOverlay,omitempty"`
	Worktrees      WorktreesConfig     `json:"worktrees"`
}

func toConfigFileV7(cfg Config) configFileV7 {
	v6 := toConfigFileV6(cfg)
	ver := v6.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	ch := cfg.UpdateChannel
	if ch == "" {
		ch = UpdateChannelStable
	}
	return configFileV7{
		SchemaVersion:  ver,
		UI:             v6.UI,
		Network:        v6.Network,
		Runtimes:       v6.Runtimes,
		BackupsAndLogs: v6.BackupsAndLogs,
		Desktop: configDesktopV7{
			LaunchAtStartup:      v6.Desktop.LaunchAtStartup,
			StartMinimized:       v6.Desktop.StartMinimized,
			AutoStartServices:    v6.Desktop.AutoStartServices,
			AutoStartTray:        v6.Desktop.AutoStartTray,
			MinimizeToTray:       v6.Desktop.MinimizeToTray,
			NotificationsEnabled: v6.Desktop.NotificationsEnabled,
			AutoCheckUpdates:     v6.Desktop.AutoCheckUpdates,
			UpdateChannel:        ch,
			GlobalHotkey:         v6.Desktop.GlobalHotkey,
		},
		Safety:        v6.Safety,
		MCP:           v6.MCP,
		Modules:       v6.Modules,
		Overrides:     v6.Overrides,
		Daemon:        v6.Daemon,
		Remotes:       v6.Remotes,
		Proxy:         v6.Proxy,
		WindowSync:    v6.WindowSync,
		ActiveOverlay: v6.ActiveOverlay,
		Worktrees:     v6.Worktrees,
	}
}

func fromConfigFileV7(v7 configFileV7) Config {
	cfg := fromConfigFileV6(configFileV6{
		SchemaVersion:  v7.SchemaVersion,
		UI:             v7.UI,
		Network:        v7.Network,
		Runtimes:       v7.Runtimes,
		BackupsAndLogs: v7.BackupsAndLogs,
		Desktop: configDesktopV4{
			LaunchAtStartup:      v7.Desktop.LaunchAtStartup,
			StartMinimized:       v7.Desktop.StartMinimized,
			AutoStartServices:    v7.Desktop.AutoStartServices,
			AutoStartTray:        v7.Desktop.AutoStartTray,
			MinimizeToTray:       v7.Desktop.MinimizeToTray,
			NotificationsEnabled: v7.Desktop.NotificationsEnabled,
			AutoCheckUpdates:     v7.Desktop.AutoCheckUpdates,
			GlobalHotkey:         v7.Desktop.GlobalHotkey,
		},
		Safety:        v7.Safety,
		MCP:           v7.MCP,
		Modules:       v7.Modules,
		Overrides:     v7.Overrides,
		Daemon:        v7.Daemon,
		Remotes:       v7.Remotes,
		Proxy:         v7.Proxy,
		WindowSync:    v7.WindowSync,
		ActiveOverlay: v7.ActiveOverlay,
		Worktrees:     v7.Worktrees,
	})
	cfg.UpdateChannel = v7.Desktop.UpdateChannel
	return cfg
}

func marshalConfigV7(cfg Config) ([]byte, error) {
	v7 := toConfigFileV7(cfg)
	v7.SchemaVersion = CurrentSchemaVersion
	data, err := json.MarshalIndent(v7, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v7: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV7(data []byte, p Paths) (Config, error) {
	v7 := toConfigFileV7(Defaults(p))
	if err := json.Unmarshal(data, &v7); err != nil {
		return Config{}, fmt.Errorf("parse config v7: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v7 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v7.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV7(v7), nil
}

// migrateConfigToV7 losslessly upgrades schemaVersion 4, 5, or 6 config JSON bytes to v7
// while preserving proxy.engine, explicit false booleans, and safe opt-in defaults for
// newly introduced v7 fields (daemon.ownMCP=false, daemon.ownPTY=false).
// Versions below 4 are rejected with an explicit upgrade-via-v7.x error.
func migrateConfigToV7(data []byte, version int, p Paths) (Config, error) {
	if version < 4 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	def := Defaults(p)
	var (
		cfg Config
		err error
	)
	switch version {
	case 6:
		cfg, err = decodeConfigV6(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Daemon.OwnMCP = false
		cfg.Daemon.OwnPTY = false
	case 5:
		cfg, err = decodeConfigV5(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
		cfg.Daemon.OwnMCP = false
		cfg.Daemon.OwnPTY = false
	case 4:
		cfg, err = decodeConfigV4(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.WindowSync = def.WindowSync
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
		cfg.Daemon.OwnMCP = false
		cfg.Daemon.OwnPTY = false
	default:
		return Config{}, fmt.Errorf("unsupported migration source schemaVersion %d", version)
	}
	cfg.SchemaVersion = CurrentSchemaVersion
	if cfg.UpdateChannel == "" {
		cfg.UpdateChannel = def.UpdateChannel
	}
	return Normalize(cfg, p), nil
}

func validateConfigV7(cfg Config) error {
	return validateConfigV6(cfg)
}

func normalizeConfigV7(cfg *Config) {
	normalizeConfigV6(cfg)
}
