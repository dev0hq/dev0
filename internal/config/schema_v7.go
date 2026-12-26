package config

import (
	"encoding/json"
	"fmt"
)

type configDesktopV7 = configDesktopSection

type configFileV7 struct {
	SchemaVersion  int                      `json:"schemaVersion"`
	UI             configUISection          `json:"ui"`
	Network        configNetworkSection     `json:"network"`
	Runtimes       configRuntimesSection    `json:"runtimes"`
	BackupsAndLogs configBackupsLogsSection `json:"backupsAndLogs"`
	Desktop        configDesktopV7          `json:"desktop"`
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

func toConfigFileV7(cfg Config) configFileV7 {
	v8 := toConfigFileV8(cfg)
	return configFileV7(v8)
}

func fromConfigFileV7(v7 configFileV7) Config {
	return fromConfigFileV8(configFileV8(v7))
}

func marshalConfigV7(cfg Config) ([]byte, error) {
	v7 := toConfigFileV7(cfg)
	v7.SchemaVersion = 7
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

func validateConfigV7(cfg Config) error {
	return validateConfigV6(cfg)
}

func normalizeConfigV7(cfg *Config) {
	normalizeConfigV6(cfg)
}
