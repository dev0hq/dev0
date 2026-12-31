package config

import (
	"encoding/json"
	"fmt"
)

// configFileV10 is the canonical v11.0.0 sectioned global configuration layout (schemaVersion 10).
// Direct migration from schemaVersion 6 and below is retired; v7, v8, and v9 migrate losslessly.
type configFileV10 struct {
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

func toConfigFileV10(cfg Config) configFileV10 {
	v9 := toConfigFileV9(cfg)
	v9.SchemaVersion = CurrentSchemaVersion
	return configFileV10(v9)
}

func fromConfigFileV10(v10 configFileV10) Config {
	return fromConfigFileV9(configFileV9(v10))
}

func decodeConfigV10(data []byte, p Paths) (Config, error) {
	v10 := toConfigFileV10(Defaults(p))
	if err := json.Unmarshal(data, &v10); err != nil {
		return Config{}, fmt.Errorf("parse config v10: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v10 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v10.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV10(v10), nil
}

func validateConfigV10(cfg Config) error {
	return validateConfigV9(cfg)
}

func normalizeConfigV10(cfg *Config) {
	normalizeConfigV9(cfg)
}
