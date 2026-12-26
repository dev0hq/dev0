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
}

func toConfigFileV5(cfg Config) configFileV5 {
	v8 := toConfigFileV8(cfg)
	return configFileV5{
		SchemaVersion:  v8.SchemaVersion,
		UI:             v8.UI,
		Network:        v8.Network,
		Runtimes:       v8.Runtimes,
		BackupsAndLogs: v8.BackupsAndLogs,
		Desktop:        v8.Desktop,
		Safety:         v8.Safety,
		MCP:            v8.MCP,
		Modules:        v8.Modules,
		Overrides:      v8.Overrides,
		Daemon:         v8.Daemon,
		Remotes:        v8.Remotes,
		Proxy:          v8.Proxy,
		WindowSync:     v8.WindowSync,
		ActiveOverlay:  v8.ActiveOverlay,
	}
}

func fromConfigFileV5(v5 configFileV5) Config {
	cfg := fromConfigFileV8(configFileV8{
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
		WindowSync:     v5.WindowSync,
		ActiveOverlay:  v5.ActiveOverlay,
	})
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
