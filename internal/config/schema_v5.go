package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// WindowSyncConfig configures multi-window live state synchronization across dev0 windows and dev0d.
type WindowSyncConfig struct {
	Enabled             bool `json:"enabled"`
	SyncActiveWorkspace bool `json:"syncActiveWorkspace"`
}

var overlayNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

type configFileV5 struct {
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
	WindowSync     WindowSyncConfig    `json:"windowSync"`
	ActiveOverlay  string              `json:"activeOverlay,omitempty"`
}

func toConfigFileV5(cfg Config) configFileV5 {
	v4 := toConfigFileV4(cfg)
	ver := v4.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	return configFileV5{
		SchemaVersion:  ver,
		UI:             v4.UI,
		Network:        v4.Network,
		Runtimes:       v4.Runtimes,
		BackupsAndLogs: v4.BackupsAndLogs,
		Desktop:        v4.Desktop,
		Safety:         v4.Safety,
		MCP:            v4.MCP,
		Modules:        v4.Modules,
		Overrides:      v4.Overrides,
		Daemon:         v4.Daemon,
		Remotes:        v4.Remotes,
		Proxy:          v4.Proxy,
		WindowSync:     cfg.WindowSync,
		ActiveOverlay:  strings.TrimSpace(cfg.ActiveOverlay),
	}
}

func fromConfigFileV5(v5 configFileV5) Config {
	cfg := fromConfigFileV4(configFileV4{
		SchemaVersion:  v5.SchemaVersion,
		UI:             v5.UI,
		Network:        v5.Network,
		Runtimes:       v5.Runtimes,
		BackupsAndLogs: v5.BackupsAndLogs,
		Desktop:        v5.Desktop,
		Safety:         v5.Safety,
		MCP:            v5.MCP,
		Modules:        v5.Modules,
		Overrides:      v5.Overrides,
		Daemon:         v5.Daemon,
		Remotes:        v5.Remotes,
		Proxy:          v5.Proxy,
	})
	cfg.WindowSync = v5.WindowSync
	cfg.ActiveOverlay = strings.TrimSpace(v5.ActiveOverlay)
	return cfg
}

func marshalConfigV5(cfg Config) ([]byte, error) {
	v5 := toConfigFileV5(cfg)
	data, err := json.MarshalIndent(v5, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v5: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV5(data []byte, p Paths) (Config, error) {
	v5 := toConfigFileV5(Defaults(p))
	if err := json.Unmarshal(data, &v5); err != nil {
		return Config{}, fmt.Errorf("parse config v5: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v5 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v5.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV5(v5), nil
}

// migrateConfigToV5 losslessly upgrades schemaVersion 2, 3, or 4 config JSON bytes to v5
// while preserving the user's proxy engine choice, explicit false booleans, and defaults
// for newly introduced v5 fields.
func migrateConfigToV5(data []byte, version int, p Paths) (Config, error) {
	var (
		cfg Config
		err error
	)
	switch version {
	case 4:
		cfg, err = decodeConfigV4(data, p)
		if err != nil {
			return Config{}, err
		}
		// Seed new v5 defaults when migrating from v4.
		def := Defaults(p)
		cfg.WindowSync = def.WindowSync
	case 2, 3:
		cfg, err = decodeConfigV3(data, p)
		if err != nil {
			return Config{}, err
		}
		def := Defaults(p)
		cfg.WindowSync = def.WindowSync
		pe := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
		if pe != "nginx" && pe != "caddy" && pe != "apache" && pe != "native" {
			if ws := strings.ToLower(strings.TrimSpace(cfg.WebServer)); ws == "nginx" || ws == "caddy" || ws == "apache" || ws == "native" {
				cfg.Proxy.Engine = ws
			} else {
				cfg.Proxy.Engine = "nginx"
			}
		}
		cfg.WebServer = cfg.Proxy.Engine
	default:
		return Config{}, fmt.Errorf("unsupported migration source schemaVersion %d", version)
	}
	cfg.SchemaVersion = CurrentSchemaVersion
	return Normalize(cfg, p), nil
}

func validateConfigV5(cfg Config) error {
	ov := strings.TrimSpace(cfg.ActiveOverlay)
	if ov != "" {
		if hasControlChars(ov) || !overlayNamePattern.MatchString(ov) {
			return fmt.Errorf("invalid activeOverlay %q", cfg.ActiveOverlay)
		}
	}
	return nil
}

func normalizeConfigV5(cfg *Config) {
	if cfg == nil {
		return
	}
	ov := strings.TrimSpace(cfg.ActiveOverlay)
	if ov != "" && (hasControlChars(ov) || !overlayNamePattern.MatchString(ov)) {
		ov = ""
	}
	cfg.ActiveOverlay = ov
}
