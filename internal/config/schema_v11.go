package config

import (
	"encoding/json"
	"fmt"
)

// configFileV11 is the canonical v12.0.0 sectioned global configuration layout (schemaVersion 11).
// Direct migration from schemaVersion 7 and below is retired; v8, v9, and v10 migrate losslessly.
type configFileV11 struct {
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

func toConfigFileV11(cfg Config) configFileV11 {
	v10 := toConfigFileV10(cfg)
	v10.SchemaVersion = CurrentSchemaVersion
	return configFileV11(v10)
}

func fromConfigFileV11(v11 configFileV11) Config {
	return fromConfigFileV10(configFileV10(v11))
}

func marshalConfigV11(cfg Config) ([]byte, error) {
	v11 := toConfigFileV11(cfg)
	data, err := json.MarshalIndent(v11, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v11: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV11(data []byte, p Paths) (Config, error) {
	v11 := toConfigFileV11(Defaults(p))
	if err := json.Unmarshal(data, &v11); err != nil {
		return Config{}, fmt.Errorf("parse config v11: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v11 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v11.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV11(v11), nil
}

// migrateConfigToV11 losslessly upgrades schemaVersion 8, 9, or 10 config JSON bytes to v11
// while preserving proxy.engine, mcp.enabled, activeOverlay, windowSync, worktrees, and explicit
// false booleans. Versions below 8 are rejected with an explicit upgrade-via-v11.x error.
func migrateConfigToV11(data []byte, version int, p Paths) (Config, error) {
	if version < 8 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	def := Defaults(p)
	var (
		cfg Config
		err error
	)
	switch version {
	case 10:
		cfg, err = decodeConfigV10(data, p)
		if err != nil {
			return Config{}, err
		}
	case 9:
		cfg, err = decodeConfigV9(data, p)
		if err != nil {
			return Config{}, err
		}
		preserveOmittedDaemonFlags(data, &cfg, "ownMCP", "ownDataPlane")
	case 8:
		cfg, err = decodeConfigV8(data, p)
		if err != nil {
			return Config{}, err
		}
		preserveOmittedDaemonFlags(data, &cfg, "ownMCP", "ownDataPlane")
	default:
		return Config{}, fmt.Errorf("unsupported migration source schemaVersion %d", version)
	}
	cfg.SchemaVersion = CurrentSchemaVersion
	if cfg.UpdateChannel == "" {
		cfg.UpdateChannel = def.UpdateChannel
	}
	return Normalize(cfg, p), nil
}

func validateConfigV11(cfg Config) error {
	return validateConfigV10(cfg)
}

func normalizeConfigV11(cfg *Config) {
	normalizeConfigV10(cfg)
}
