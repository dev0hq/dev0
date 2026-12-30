package config

import (
	"encoding/json"
	"fmt"
	"strings"
)

// configFileV9 is the canonical v10.0.0 sectioned global configuration layout (schemaVersion 9).
// Direct migration from schemaVersion 5 and below is retired; v6, v7, and v8 migrate losslessly.
type configFileV9 struct {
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

func toConfigFileV9(cfg Config) configFileV9 {
	v8 := toConfigFileV8(cfg)
	v8.SchemaVersion = CurrentSchemaVersion
	return configFileV9(v8)
}

func fromConfigFileV9(v9 configFileV9) Config {
	return fromConfigFileV8(configFileV8(v9))
}

func marshalConfigV9(cfg Config) ([]byte, error) {
	v9 := toConfigFileV9(cfg)
	data, err := json.MarshalIndent(v9, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v9: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV9(data []byte, p Paths) (Config, error) {
	v9 := toConfigFileV9(Defaults(p))
	if err := json.Unmarshal(data, &v9); err != nil {
		return Config{}, fmt.Errorf("parse config v9: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v9 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v9.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV9(v9), nil
}

// migrateConfigToV9 losslessly upgrades schemaVersion 6, 7, or 8 config JSON bytes to v9
// while preserving proxy.engine, mcp.enabled, activeOverlay, windowSync, and explicit false booleans.
// Fresh installs receive daemon.ownMCP=true and daemon.ownDataPlane=true via Defaults(p);
// migrated v6/v7 configs preserve conservative false defaults for newly introduced daemon flags,
// and migrated v8 configs preserve their existing daemon.ownMCP / daemon.ownDataPlane settings.
// Versions below 6 are rejected with an explicit upgrade-via-v9.x error.
func migrateConfigToV9(data []byte, version int, p Paths) (Config, error) {
	if version < 6 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	def := Defaults(p)
	var (
		cfg Config
		err error
	)
	switch version {
	case 8:
		cfg, err = decodeConfigV8(data, p)
		if err != nil {
			return Config{}, err
		}
		preserveOmittedDaemonFlags(data, &cfg, "ownMCP", "ownDataPlane")
	case 7:
		cfg, err = decodeConfigV7(data, p)
		if err != nil {
			return Config{}, err
		}
		preserveOmittedDaemonFlags(data, &cfg, "ownMCP")
		cfg.Daemon.OwnDataPlane = false
	case 6:
		cfg, err = decodeConfigV6(data, p)
		if err != nil {
			return Config{}, err
		}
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

func preserveOmittedDaemonFlags(data []byte, cfg *Config, keys ...string) {
	var raw struct {
		Daemon map[string]json.RawMessage `json:"daemon"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return
	}
	hasKey := func(want string) bool {
		for k := range raw.Daemon {
			if strings.EqualFold(k, want) {
				return true
			}
		}
		return false
	}
	for _, k := range keys {
		if hasKey(k) {
			continue
		}
		switch k {
		case "ownMCP":
			cfg.Daemon.OwnMCP = false
		case "ownDataPlane":
			cfg.Daemon.OwnDataPlane = false
		}
	}
}

func validateConfigV9(cfg Config) error {
	return validateConfigV8(cfg)
}

func normalizeConfigV9(cfg *Config) {
	normalizeConfigV8(cfg)
}
