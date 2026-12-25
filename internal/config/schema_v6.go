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
	Worktrees      WorktreesConfig     `json:"worktrees"`
}

func toConfigFileV6(cfg Config) configFileV6 {
	v5 := toConfigFileV5(cfg)
	ver := v5.SchemaVersion
	if ver <= 0 {
		ver = CurrentSchemaVersion
	}
	return configFileV6{
		SchemaVersion:  ver,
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
		Worktrees:      cfg.Worktrees,
	}
}

func fromConfigFileV6(v6 configFileV6) Config {
	cfg := fromConfigFileV5(configFileV5{
		SchemaVersion:  v6.SchemaVersion,
		UI:             v6.UI,
		Network:        v6.Network,
		Runtimes:       v6.Runtimes,
		BackupsAndLogs: v6.BackupsAndLogs,
		Desktop:        v6.Desktop,
		Safety:         v6.Safety,
		MCP:            v6.MCP,
		Modules:        v6.Modules,
		Overrides:      v6.Overrides,
		Daemon:         v6.Daemon,
		Remotes:        v6.Remotes,
		Proxy:          v6.Proxy,
		WindowSync:     v6.WindowSync,
		ActiveOverlay:  v6.ActiveOverlay,
	})
	cfg.Worktrees = v6.Worktrees
	return cfg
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

// migrateConfigToV6 losslessly upgrades schemaVersion 3, 4, or 5 config JSON bytes to v6
// while preserving the user's proxy engine choice, explicit false booleans, and safe
// defaults for newly introduced v6 fields (daemon ownership toggles, worktrees, mcp.policy).
func migrateConfigToV6(data []byte, version int, p Paths) (Config, error) {
	def := Defaults(p)
	var (
		cfg Config
		err error
	)
	switch version {
	case 5:
		cfg, err = decodeConfigV5(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
	case 4:
		cfg, err = decodeConfigV4(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.WindowSync = def.WindowSync
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
	case 3:
		cfg, err = decodeConfigV3(data, p)
		if err != nil {
			return Config{}, err
		}
		cfg.WindowSync = def.WindowSync
		cfg.Worktrees = def.Worktrees
		cfg.MCP.Policy = def.MCP.Policy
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
