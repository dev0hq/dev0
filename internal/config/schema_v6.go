package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// MCPPolicyConfig configures AI/MCP session-scoped safety policies in schemaVersion 6.
type MCPPolicyConfig struct {
	AllowNonProdSessionRules bool `json:"allowNonProdSessionRules"`
	MaxSessionRuleTTLMin     int  `json:"maxSessionRuleTtlMin,omitempty"`
	AuditExportMaxRows       int  `json:"auditExportMaxRows,omitempty"`
}

// WorktreesConfig configures defaults for ephemeral branch worktree stacks in schemaVersion 6.
type WorktreesConfig struct {
	BaseDir      string `json:"baseDir,omitempty"`
	DomainSuffix string `json:"domainSuffix,omitempty"`
	AutoCloneDB  bool   `json:"autoCloneDb"`
	AutoCleanup  bool   `json:"autoCleanup"`
	MaxActive    int    `json:"maxActive,omitempty"`
}

var worktreeSuffixPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,61}[a-z0-9])?$`)

type configFileV6 struct {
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

func toConfigFileV6(cfg Config) configFileV6 {
	v8 := toConfigFileV8(cfg)
	ver := v8.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	return configFileV6{
		SchemaVersion:  ver,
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
		Worktrees:      cfg.Worktrees,
	}
}

func fromConfigFileV6(v6 configFileV6) Config {
	return fromConfigFileV8(configFileV8(v6))
}

func marshalConfigV6(cfg Config) ([]byte, error) {
	v6 := toConfigFileV6(cfg)
	data, err := json.MarshalIndent(v6, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config v6: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeConfigV6(data []byte, p Paths) (Config, error) {
	v6 := toConfigFileV6(Defaults(p))
	if err := json.Unmarshal(data, &v6); err != nil {
		return Config{}, fmt.Errorf("parse config v6: %w", err)
	}
	var rawSections struct {
		Overrides map[string]json.RawMessage `json:"overrides"`
	}
	if err := json.Unmarshal(data, &rawSections); err == nil && rawSections.Overrides != nil {
		if kbRaw, hasKB := rawSections.Overrides["keybindings"]; hasKB {
			var kb map[string]string
			if err := json.Unmarshal(kbRaw, &kb); err != nil {
				return Config{}, fmt.Errorf("parse config v6 keybindings: %w", err)
			}
			if kb == nil {
				kb = map[string]string{}
			}
			v6.Overrides.Keybindings = kb
		}
	}
	return fromConfigFileV6(v6), nil
}

// migrateConfigToV6 rejects legacy schemaVersion < 6 (v5 direct migration retired in v10.0.0).
func migrateConfigToV6(data []byte, version int, p Paths) (Config, error) {
	if version < 6 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	return Config{}, fmt.Errorf("unsupported migration source schemaVersion %d", version)
}

func validateConfigV6(cfg Config) error {
	if err := validateConfigV5(cfg); err != nil {
		return err
	}
	wtBase := strings.TrimSpace(cfg.Worktrees.BaseDir)
	if wtBase != "" {
		if hasControlChars(wtBase) || strings.HasPrefix(wtBase, `\\`) || strings.HasPrefix(wtBase, `//`) {
			return fmt.Errorf("invalid worktrees.baseDir %q", cfg.Worktrees.BaseDir)
		}
	}
	suffix := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.Worktrees.DomainSuffix)), ".")
	if suffix != "" {
		if hasControlChars(suffix) || strings.Contains(suffix, "..") || !worktreeSuffixPattern.MatchString(suffix) {
			return fmt.Errorf("invalid worktrees.domainSuffix %q", cfg.Worktrees.DomainSuffix)
		}
	}
	if cfg.Worktrees.MaxActive < 0 || cfg.Worktrees.MaxActive > 100 {
		return fmt.Errorf("worktrees.maxActive must be between 0 and 100 (got %d)", cfg.Worktrees.MaxActive)
	}
	if cfg.MCP.Policy.MaxSessionRuleTTLMin < 0 || cfg.MCP.Policy.MaxSessionRuleTTLMin > 1440 {
		return fmt.Errorf("mcp.policy.maxSessionRuleTtlMin must be between 0 and 1440 (got %d)", cfg.MCP.Policy.MaxSessionRuleTTLMin)
	}
	if cfg.MCP.Policy.AuditExportMaxRows < 0 || cfg.MCP.Policy.AuditExportMaxRows > 50000 {
		return fmt.Errorf("mcp.policy.auditExportMaxRows must be between 0 and 50000 (got %d)", cfg.MCP.Policy.AuditExportMaxRows)
	}
	return nil
}

func normalizeConfigV6(cfg *Config) {
	if cfg == nil {
		return
	}
	normalizeConfigV5(cfg)
	cfg.Worktrees.BaseDir = strings.TrimSpace(cfg.Worktrees.BaseDir)
	if hasControlChars(cfg.Worktrees.BaseDir) || strings.HasPrefix(cfg.Worktrees.BaseDir, `\\`) || strings.HasPrefix(cfg.Worktrees.BaseDir, `//`) {
		cfg.Worktrees.BaseDir = ""
	}
	suffix := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.Worktrees.DomainSuffix)), ".")
	if suffix != "" && (hasControlChars(suffix) || strings.Contains(suffix, "..") || !worktreeSuffixPattern.MatchString(suffix)) {
		suffix = ""
	}
	cfg.Worktrees.DomainSuffix = suffix
	if cfg.Worktrees.MaxActive <= 0 || cfg.Worktrees.MaxActive > 100 {
		cfg.Worktrees.MaxActive = 10
	}
	if cfg.MCP.Policy.MaxSessionRuleTTLMin <= 0 || cfg.MCP.Policy.MaxSessionRuleTTLMin > 1440 {
		cfg.MCP.Policy.MaxSessionRuleTTLMin = 60
	}
	if cfg.MCP.Policy.AuditExportMaxRows <= 0 || cfg.MCP.Policy.AuditExportMaxRows > 50000 {
		cfg.MCP.Policy.AuditExportMaxRows = 1000
	}
}
