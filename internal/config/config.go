package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// CurrentSchemaVersion is the active on-disk schema version for config.json.
const CurrentSchemaVersion = 6

const maxConfigFileBytes = 4 << 20 // 4 MiB

var (
	tldPattern              = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	accentPattern           = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	nodeVersionValuePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.*_/\-]{0,63}$`)
)

// ValidateLoopbackBindAddress ensures addr parses strictly as a loopback IP literal (127.0.0.1 or ::1).
func ValidateLoopbackBindAddress(addr string) (string, error) {
	clean := strings.TrimSpace(addr)
	ip, err := netip.ParseAddr(clean)
	if err != nil {
		return "", fmt.Errorf("invalid bind address %q: %w", addr, err)
	}
	if !ip.IsLoopback() || ip.Zone() != "" {
		return "", fmt.Errorf("bind address %q must be a loopback address (127.0.0.1 or ::1)", addr)
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	if ip != netip.AddrFrom4([4]byte{127, 0, 0, 1}) && ip != netip.IPv6Loopback() {
		return "", fmt.Errorf("bind address %q must be 127.0.0.1 or ::1", addr)
	}
	return ip.String(), nil
}

// ThemeMode controls UI appearance resolution.
type ThemeMode string

const (
	ThemeSystem ThemeMode = "system"
	ThemeDark   ThemeMode = "dark"
	ThemeLight  ThemeMode = "light"
)

// Density controls vertical spacing across tables and lists.
type Density string

const (
	DensityCompact     Density = "compact"
	DensityComfortable Density = "comfortable"
)

// DefaultEnabledModules defines the initial rail tabs visible on first launch.
var DefaultEnabledModules = []string{
	"services",
	"sites",
	"logs",
	"ssh",
	"database",
	"redis",
	"http",
	"reviews",
	"terminal",
	"settings",
}

// EditorConfig defines a user-configured IDE or text editor entry in config.json.
type EditorConfig struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Path string   `json:"path"`
	Args []string `json:"args,omitempty"`
}

// StackProfile captures a switchable dev0 stack preset (PHP version, default editor, web server, node version, ports, services).
type StackProfile struct {
	Name            string         `json:"name"`
	ActivePHP       string         `json:"activePhp,omitempty"`
	DefaultEditor   string         `json:"defaultEditor,omitempty"`
	WebServer       string         `json:"webServer,omitempty"`
	NodeVersion     string         `json:"nodeVersion,omitempty"`
	ServicePorts    map[string]int `json:"servicePorts,omitempty"`
	EnabledServices []string       `json:"enabledServices,omitempty"`
}

// DaemonConfig configures the optional local dev0 background daemon.
type DaemonConfig struct {
	Enabled        bool `json:"enabled"`
	AutoStart      bool `json:"autoStart"`
	IdleTimeoutSec int  `json:"idleTimeoutSec"`
	OwnProxy       bool `json:"ownProxy"`
	OwnTunnels     bool `json:"ownTunnels"`
	OwnScheduler   bool `json:"ownScheduler"`
}

// RemotesConfig configures default behavior for remote SSH devboxes.
type RemotesConfig struct {
	DefaultTimeoutSec int  `json:"defaultTimeoutSec"`
	AllowAutoTunnel   bool `json:"allowAutoTunnel"`
}

// ProxyConfig configures the local reverse-proxy engine and ports.
type ProxyConfig struct {
	Engine           string `json:"engine"` // native | nginx | caddy | apache
	HTTPPort         int    `json:"httpPort"`
	HTTPSPort        int    `json:"httpsPort"`
	TrafficCapture   bool   `json:"trafficCapture"`
	FastCGIKeepAlive bool   `json:"fastCgiKeepAlive"`
}

// MCPConfig configures the opt-in local MCP server and HTTP hub.
type MCPConfig struct {
	Enabled bool            `json:"enabled"`
	Mode    string          `json:"mode,omitempty"` // read-only | interactive-write
	Port    int             `json:"port,omitempty"` // 0 (ephemeral) or 1024..65535
	Policy  MCPPolicyConfig `json:"policy"`
}

// Config is the user-editable global configuration persisted at %AppData%\dev0\config.json.
type Config struct {
	SchemaVersion        int               `json:"schemaVersion,omitempty"`
	Theme                ThemeMode         `json:"theme"`
	AccentOverride       string            `json:"accentOverride,omitempty"`
	Density              Density           `json:"density"`
	FontSize             int               `json:"fontSize"`
	WWWRoots             []string          `json:"wwwRoots"`
	TLD                  string            `json:"tld"`
	BindAddress          string            `json:"bindAddress"`
	WebServer            string            `json:"webServer,omitempty"` // nginx | caddy | apache | native
	DNSEnabled           bool              `json:"dnsEnabled,omitempty"`
	DNSPort              int               `json:"dnsPort,omitempty"`
	RuntimeDir           string            `json:"runtimeDir"`
	BackupDir            string            `json:"backupDir"`
	BackupRetention      int               `json:"backupRetention"`
	BackupSchedule       string            `json:"backupSchedule,omitempty"` // off | hourly | daily
	LogRotateMaxMB       int               `json:"logRotateMaxMb,omitempty"`
	LogRotateKeep        int               `json:"logRotateKeep,omitempty"`
	ActivePHP            string            `json:"activePhp,omitempty"`
	DefaultEditor        string            `json:"defaultEditor,omitempty"`
	CustomEditors        []EditorConfig    `json:"customEditors,omitempty"`
	Profiles             []StackProfile    `json:"profiles,omitempty"`
	LaunchAtStartup      bool              `json:"launchAtStartup"`
	StartMinimized       bool              `json:"startMinimized"`
	AutoStartServices    bool              `json:"autoStartServices"`
	AutoStartTray        bool              `json:"autoStartTray"`
	MinimizeToTray       bool              `json:"minimizeToTray"`
	NotificationsEnabled bool              `json:"notificationsEnabled"`
	AutoCheckUpdates     bool              `json:"autoCheckUpdates"`
	MCPEnabled           bool              `json:"mcpEnabled,omitempty"`
	MCP                  MCPConfig         `json:"mcp"`
	TranslucentBackdrop  bool              `json:"translucentBackdrop"`
	GlobalHotkey         string            `json:"globalHotkey,omitempty"`
	SafeModeDefault      bool              `json:"safeModeDefault"`
	EnabledModules       []string          `json:"enabledModules"`
	DisabledModules      []string          `json:"disabledModules"`
	Keybindings          map[string]string `json:"keybindings,omitempty"`
	Hooks                map[string]string `json:"hooks,omitempty"`
	ServicePorts         map[string]int    `json:"servicePorts,omitempty"`
	ServiceBinaries      map[string]string `json:"serviceBinaries,omitempty"`
	SiteNodeVersions     map[string]string `json:"siteNodeVersions,omitempty"`
	Daemon               DaemonConfig      `json:"daemon"`
	Remotes              RemotesConfig     `json:"remotes"`
	Proxy                ProxyConfig       `json:"proxy"`
	WindowSync           WindowSyncConfig  `json:"windowSync"`
	ActiveOverlay        string            `json:"activeOverlay,omitempty"`
	Worktrees            WorktreesConfig   `json:"worktrees"`
}

// Paths holds resolved directories used by dev0 on Windows.
type Paths struct {
	BaseDir     string `json:"baseDir"`
	ConfigFile  string `json:"configFile"`
	Database    string `json:"database"`
	ServicesDir string `json:"servicesDir"`
	LogsDir     string `json:"logsDir"`
	RuntimesDir string `json:"runtimesDir"`
	BackupsDir  string `json:"backupsDir"`
	CertsDir    string `json:"certsDir"`
}

// ResolvePaths computes standard dev0 paths under os.UserConfigDir() (Windows %AppData%).
func ResolvePaths(overrideBase string) (Paths, error) {
	base := strings.TrimSpace(overrideBase)
	if base == "" {
		root, err := os.UserConfigDir()
		if err != nil {
			return Paths{}, fmt.Errorf("resolve user config dir: %w", err)
		}
		base = filepath.Join(root, "dev0")
	}
	return Paths{
		BaseDir:     base,
		ConfigFile:  filepath.Join(base, "config.json"),
		Database:    filepath.Join(base, "dev0.db"),
		ServicesDir: filepath.Join(base, "services.d"),
		LogsDir:     filepath.Join(base, "logs"),
		RuntimesDir: filepath.Join(base, "runtimes"),
		BackupsDir:  filepath.Join(base, "backups"),
		CertsDir:    filepath.Join(base, "certs"),
	}, nil
}

// EnsureDirs creates all required application directories.
func (p Paths) EnsureDirs() error {
	for _, dir := range []string{p.BaseDir, p.ServicesDir, p.LogsDir, p.RuntimesDir, p.BackupsDir, p.CertsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create dir %s: %w", dir, err)
		}
	}
	return nil
}

// Defaults returns the safe baseline configuration (127.0.0.1 bind, system theme, safe mode ON).
func Defaults(p Paths) Config {
	home, _ := os.UserHomeDir()
	defaultWWW := filepath.Join(home, "www")
	if home == "" {
		defaultWWW = `D:\www`
	}
	return Config{
		SchemaVersion:        CurrentSchemaVersion,
		Theme:                ThemeSystem,
		Density:              DensityComfortable,
		FontSize:             14,
		WWWRoots:             []string{defaultWWW},
		TLD:                  "test",
		BindAddress:          "127.0.0.1",
		WebServer:            "native",
		DNSEnabled:           false,
		DNSPort:              5353,
		RuntimeDir:           p.RuntimesDir,
		BackupDir:            p.BackupsDir,
		BackupRetention:      10,
		LogRotateMaxMB:       10,
		LogRotateKeep:        3,
		LaunchAtStartup:      false,
		StartMinimized:       false,
		AutoStartServices:    false,
		AutoStartTray:        false,
		MinimizeToTray:       true,
		NotificationsEnabled: true,
		AutoCheckUpdates:     false,
		MCPEnabled:           false,
		MCP: MCPConfig{
			Enabled: false,
			Mode:    "read-only",
			Port:    0,
			Policy: MCPPolicyConfig{
				AllowNonProdSessionRules: true,
				MaxSessionRuleTTLMin:     60,
				AuditExportMaxRows:       1000,
			},
		},
		TranslucentBackdrop: false,
		GlobalHotkey:        "",
		SafeModeDefault:     true,
		EnabledModules:      slices.Clone(DefaultEnabledModules),
		DisabledModules:     []string{},
		Keybindings: map[string]string{
			"palette": "Ctrl+K",
			"logs":    "Ctrl+`",
			"refresh": "Ctrl+R",
		},
		Hooks: map[string]string{},
		Daemon: DaemonConfig{
			Enabled:        true,
			AutoStart:      true,
			IdleTimeoutSec: 300,
		},
		Remotes: RemotesConfig{
			DefaultTimeoutSec: 30,
			AllowAutoTunnel:   false,
		},
		Proxy: ProxyConfig{
			Engine:           "native",
			HTTPPort:         80,
			HTTPSPort:        443,
			TrafficCapture:   false,
			FastCGIKeepAlive: true,
		},
		WindowSync: WindowSyncConfig{
			Enabled:             true,
			SyncActiveWorkspace: true,
		},
		Worktrees: WorktreesConfig{
			AutoCloneDB: false,
			AutoCleanup: true,
			MaxActive:   10,
		},
	}
}

// Load reads config.json layered over defaults. Missing config.json creates a default v6 file.
// v3, v4, and v5 sectioned files are backed up and atomically migrated to schemaVersion 6 while preserving
// the user's chosen proxy engine. Legacy files (< v3, including v2) are rejected with an upgrade error.
func Load(p Paths) (Config, error) {
	if err := p.EnsureDirs(); err != nil {
		return Config{}, err
	}
	data, err := fsutil.ReadFileCapped(p.ConfigFile, maxConfigFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Defaults(p)
			if saveErr := Save(p, cfg); saveErr != nil {
				return Config{}, saveErr
			}
			return cfg, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", p.ConfigFile, err)
	}
	version, err := peekSchemaVersion(data)
	if err != nil {
		return Config{}, fmt.Errorf("read config %s: %w", p.ConfigFile, err)
	}
	if version > CurrentSchemaVersion {
		return Config{}, fmt.Errorf("unsupported config schemaVersion %d (max supported: %d)", version, CurrentSchemaVersion)
	}
	if version < 0 {
		return Config{}, fmt.Errorf("invalid config schemaVersion %d", version)
	}
	if version < 3 {
		return Config{}, errConfigLegacyUnsupported(version)
	}
	if version == CurrentSchemaVersion {
		cfg, err := decodeConfigV6(data, p)
		if err != nil {
			return Config{}, fmt.Errorf("parse config %s: %w", p.ConfigFile, err)
		}
		return Normalize(cfg, p), nil
	}
	// Migrate v3/v4/v5 sectioned JSON losslessly to canonical v6 format, preserving the existing engine choice.
	cfg, err := migrateConfigToV6(data, version, p)
	if err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", p.ConfigFile, err)
	}
	if err := backupLegacyConfig(p.ConfigFile, version, data); err != nil {
		return Config{}, fmt.Errorf("backup v%d config %s: %w", version, p.ConfigFile, err)
	}
	if err := Save(p, cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate rejects invalid user-supplied configuration values before persistence.
// Empty/zero values for optional fields are accepted and filled by Normalize.
func Validate(cfg Config) error {
	if cfg.Theme != "" && cfg.Theme != ThemeSystem && cfg.Theme != ThemeDark && cfg.Theme != ThemeLight {
		return fmt.Errorf("invalid theme %q (use system, dark, or light)", cfg.Theme)
	}
	if cfg.Density != "" && cfg.Density != DensityCompact && cfg.Density != DensityComfortable {
		return fmt.Errorf("invalid density %q (use compact or comfortable)", cfg.Density)
	}
	if cfg.FontSize != 0 && (cfg.FontSize < 12 || cfg.FontSize > 18) {
		return fmt.Errorf("fontSize must be between 12 and 18 (got %d)", cfg.FontSize)
	}
	if accent := strings.TrimSpace(cfg.AccentOverride); accent != "" && !accentPattern.MatchString(accent) {
		return fmt.Errorf("accentOverride must be a #RRGGBB hex color (got %q)", cfg.AccentOverride)
	}
	if tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TLD)), "."); tld != "" && !tldPattern.MatchString(tld) {
		return fmt.Errorf("invalid local TLD %q", cfg.TLD)
	}
	if addr := strings.TrimSpace(cfg.BindAddress); addr != "" {
		if _, err := ValidateLoopbackBindAddress(addr); err != nil {
			return err
		}
	}
	if ws := strings.ToLower(strings.TrimSpace(cfg.WebServer)); ws != "" && ws != "nginx" && ws != "caddy" && ws != "apache" && ws != "native" {
		return fmt.Errorf("invalid webServer %q (use nginx, caddy, apache, or native)", cfg.WebServer)
	}
	if cfg.Daemon.IdleTimeoutSec < 0 || cfg.Daemon.IdleTimeoutSec > 86400 {
		return fmt.Errorf("daemon.idleTimeoutSec must be between 0 and 86400 (got %d)", cfg.Daemon.IdleTimeoutSec)
	}
	if cfg.Remotes.DefaultTimeoutSec < 0 || cfg.Remotes.DefaultTimeoutSec > 3600 {
		return fmt.Errorf("remotes.defaultTimeoutSec must be between 0 and 3600 (got %d)", cfg.Remotes.DefaultTimeoutSec)
	}
	if pe := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine)); pe != "" && pe != "nginx" && pe != "caddy" && pe != "apache" && pe != "native" {
		return fmt.Errorf("invalid proxy.engine %q (use nginx, caddy, apache, or native)", cfg.Proxy.Engine)
	}
	if cfg.Proxy.HTTPPort != 0 && (cfg.Proxy.HTTPPort < 1 || cfg.Proxy.HTTPPort > 65535) {
		return fmt.Errorf("proxy.httpPort must be between 1 and 65535 (got %d)", cfg.Proxy.HTTPPort)
	}
	if cfg.Proxy.HTTPSPort != 0 && (cfg.Proxy.HTTPSPort < 1 || cfg.Proxy.HTTPSPort > 65535) {
		return fmt.Errorf("proxy.httpsPort must be between 1 and 65535 (got %d)", cfg.Proxy.HTTPSPort)
	}
	if mode := strings.ToLower(strings.TrimSpace(cfg.MCP.Mode)); mode != "" && mode != "read-only" && mode != "interactive-write" {
		return fmt.Errorf("invalid mcp.mode %q (use read-only or interactive-write)", cfg.MCP.Mode)
	}
	if cfg.MCP.Port != 0 && (cfg.MCP.Port < 1024 || cfg.MCP.Port > 65535) {
		return fmt.Errorf("mcp.port must be 0 or between 1024 and 65535 (got %d)", cfg.MCP.Port)
	}
	if cfg.DNSPort != 0 && cfg.DNSPort != 53 && (cfg.DNSPort < 1024 || cfg.DNSPort > 65535) {
		return fmt.Errorf("dnsPort must be 53 or between 1024 and 65535 (got %d)", cfg.DNSPort)
	}
	if cfg.BackupRetention != 0 && (cfg.BackupRetention < 1 || cfg.BackupRetention > 100) {
		return fmt.Errorf("backupRetention must be between 1 and 100 (got %d)", cfg.BackupRetention)
	}
	if sched := strings.ToLower(strings.TrimSpace(cfg.BackupSchedule)); sched != "" && sched != "off" && sched != "hourly" && sched != "daily" {
		return fmt.Errorf("invalid backupSchedule %q (use off, hourly, or daily)", cfg.BackupSchedule)
	}
	if cfg.LogRotateMaxMB < 0 || cfg.LogRotateMaxMB > 512 {
		return fmt.Errorf("logRotateMaxMb must be between 0 and 512 (got %d)", cfg.LogRotateMaxMB)
	}
	if cfg.LogRotateKeep < 0 || cfg.LogRotateKeep > 20 {
		return fmt.Errorf("logRotateKeep must be between 0 and 20 (got %d)", cfg.LogRotateKeep)
	}
	hotkey := strings.TrimSpace(cfg.GlobalHotkey)
	if len(hotkey) > 64 || hasControlChars(hotkey) {
		return fmt.Errorf("invalid globalHotkey")
	}
	for _, root := range cfg.WWWRoots {
		trimmed := strings.TrimSpace(root)
		if hasControlChars(trimmed) || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
			return fmt.Errorf("invalid wwwRoot %q", root)
		}
	}
	for _, ed := range cfg.CustomEditors {
		if strings.TrimSpace(ed.ID) == "" || strings.TrimSpace(ed.Path) == "" {
			return fmt.Errorf("custom editor entries require id and path")
		}
		edPath := strings.TrimSpace(ed.Path)
		if hasControlChars(ed.ID) || hasControlChars(ed.Name) || hasControlChars(ed.Path) {
			return fmt.Errorf("custom editor %q contains invalid control characters", ed.ID)
		}
		if strings.HasPrefix(edPath, `\\`) || strings.HasPrefix(edPath, `//`) {
			return fmt.Errorf("custom editor %q path must not be a UNC path", ed.ID)
		}
	}
	for id, port := range cfg.ServicePorts {
		if !serviceIDPattern.MatchString(id) {
			return fmt.Errorf("invalid servicePorts key %q", id)
		}
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid override port %d for service %q", port, id)
		}
	}
	for id, bin := range cfg.ServiceBinaries {
		if !serviceIDPattern.MatchString(id) {
			return fmt.Errorf("invalid serviceBinaries key %q", id)
		}
		trimmed := strings.TrimSpace(bin)
		if trimmed == "" || hasControlChars(trimmed) || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
			return fmt.Errorf("invalid override binary %q for service %q", bin, id)
		}
	}
	for siteKey, ver := range cfg.SiteNodeVersions {
		key := strings.TrimSpace(siteKey)
		if key == "" || len(key) > 260 || hasControlChars(key) || strings.HasPrefix(key, `\\`) || strings.HasPrefix(key, `//`) {
			return fmt.Errorf("invalid siteNodeVersions key %q", siteKey)
		}
		trimmed := strings.TrimSpace(ver)
		if trimmed == "" || strings.Contains(trimmed, "..") || hasControlChars(trimmed) || !nodeVersionValuePattern.MatchString(trimmed) {
			return fmt.Errorf("invalid node version %q for site %q", ver, siteKey)
		}
	}
	return validateConfigV6(cfg)
}

// Normalize enforces safe defaults and valid bounds on user-edited config values.
func Normalize(cfg Config, p Paths) Config {
	if cfg.SchemaVersion <= 0 {
		cfg.SchemaVersion = CurrentSchemaVersion
	}
	switch cfg.Theme {
	case ThemeSystem, ThemeDark, ThemeLight:
	default:
		cfg.Theme = ThemeSystem
	}
	switch cfg.Density {
	case DensityCompact, DensityComfortable:
	default:
		cfg.Density = DensityComfortable
	}
	if cfg.FontSize < 12 || cfg.FontSize > 18 {
		cfg.FontSize = 14
	}
	cfg.TLD = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TLD)), ".")
	if !tldPattern.MatchString(cfg.TLD) {
		cfg.TLD = "test"
	}
	if validated, err := ValidateLoopbackBindAddress(cfg.BindAddress); err == nil {
		cfg.BindAddress = validated
	} else {
		cfg.BindAddress = "127.0.0.1"
	}
	if cfg.Daemon.IdleTimeoutSec <= 0 || cfg.Daemon.IdleTimeoutSec > 86400 {
		cfg.Daemon.IdleTimeoutSec = 300
	}
	if cfg.Remotes.DefaultTimeoutSec <= 0 || cfg.Remotes.DefaultTimeoutSec > 3600 {
		cfg.Remotes.DefaultTimeoutSec = 30
	}
	isEngine := func(v string) bool {
		return v == "nginx" || v == "caddy" || v == "apache" || v == "native"
	}
	pe := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	ws := strings.ToLower(strings.TrimSpace(cfg.WebServer))
	switch {
	case isEngine(pe):
		cfg.Proxy.Engine = pe
		cfg.WebServer = pe
	case isEngine(ws):
		cfg.Proxy.Engine = ws
		cfg.WebServer = ws
	default:
		cfg.Proxy.Engine = "native"
		cfg.WebServer = "native"
	}
	switch strings.ToLower(strings.TrimSpace(cfg.MCP.Mode)) {
	case "read-only", "interactive-write":
		cfg.MCP.Mode = strings.ToLower(strings.TrimSpace(cfg.MCP.Mode))
	default:
		cfg.MCP.Mode = "read-only"
	}
	if cfg.MCP.Port != 0 && (cfg.MCP.Port < 1024 || cfg.MCP.Port > 65535) {
		cfg.MCP.Port = 0
	}
	if cfg.MCPEnabled || cfg.MCP.Enabled {
		cfg.MCPEnabled = true
		cfg.MCP.Enabled = true
	}
	if cfg.Proxy.HTTPPort < 1 || cfg.Proxy.HTTPPort > 65535 {
		cfg.Proxy.HTTPPort = 80
	}
	if cfg.Proxy.HTTPSPort < 1 || cfg.Proxy.HTTPSPort > 65535 {
		cfg.Proxy.HTTPSPort = 443
	}
	if cfg.DNSPort != 53 && (cfg.DNSPort < 1024 || cfg.DNSPort > 65535) {
		cfg.DNSPort = 5353
	}
	if strings.TrimSpace(cfg.RuntimeDir) == "" {
		cfg.RuntimeDir = p.RuntimesDir
	}
	if strings.TrimSpace(cfg.BackupDir) == "" {
		cfg.BackupDir = p.BackupsDir
	}
	if cfg.BackupRetention < 1 || cfg.BackupRetention > 100 {
		cfg.BackupRetention = 10
	}
	switch strings.ToLower(strings.TrimSpace(cfg.BackupSchedule)) {
	case "hourly", "daily", "off":
		cfg.BackupSchedule = strings.ToLower(strings.TrimSpace(cfg.BackupSchedule))
	default:
		cfg.BackupSchedule = "off"
	}
	if cfg.LogRotateMaxMB <= 0 || cfg.LogRotateMaxMB > 512 {
		cfg.LogRotateMaxMB = 10
	}
	if cfg.LogRotateKeep <= 0 || cfg.LogRotateKeep > 20 {
		cfg.LogRotateKeep = 3
	}
	if cfg.DisabledModules != nil {
		seen := make(map[string]bool, len(cfg.DisabledModules))
		cleaned := make([]string, 0, len(cfg.DisabledModules))
		for _, raw := range cfg.DisabledModules {
			id := strings.TrimSpace(strings.ToLower(raw))
			if id == "" || id == "settings" || seen[id] {
				continue
			}
			seen[id] = true
			cleaned = append(cleaned, id)
		}
		cfg.DisabledModules = cleaned
		if len(cfg.EnabledModules) == 0 {
			cfg.EnabledModules = make([]string, 0, len(DefaultEnabledModules))
			for _, id := range DefaultEnabledModules {
				if !seen[id] {
					cfg.EnabledModules = append(cfg.EnabledModules, id)
				}
			}
		}
	} else if len(cfg.EnabledModules) == 0 {
		cfg.EnabledModules = slices.Clone(DefaultEnabledModules)
		cfg.DisabledModules = []string{}
	}
	cfg.GlobalHotkey = strings.TrimSpace(cfg.GlobalHotkey)
	if len(cfg.GlobalHotkey) > 64 {
		cfg.GlobalHotkey = ""
	}
	if cfg.Keybindings == nil {
		cfg.Keybindings = map[string]string{}
	}
	if cfg.Hooks == nil {
		cfg.Hooks = map[string]string{}
	}
	if len(cfg.ServicePorts) > 0 {
		cleaned := make(map[string]int, len(cfg.ServicePorts))
		for id, port := range cfg.ServicePorts {
			if serviceIDPattern.MatchString(id) && port >= 1 && port <= 65535 {
				cleaned[id] = port
			}
		}
		if len(cleaned) > 0 {
			cfg.ServicePorts = cleaned
		} else {
			cfg.ServicePorts = nil
		}
	} else {
		cfg.ServicePorts = nil
	}
	if len(cfg.ServiceBinaries) > 0 {
		cleaned := make(map[string]string, len(cfg.ServiceBinaries))
		for id, bin := range cfg.ServiceBinaries {
			trimmed := strings.TrimSpace(bin)
			if serviceIDPattern.MatchString(id) && trimmed != "" && !hasControlChars(trimmed) && !strings.HasPrefix(trimmed, `\\`) && !strings.HasPrefix(trimmed, `//`) {
				cleaned[id] = trimmed
			}
		}
		if len(cleaned) > 0 {
			cfg.ServiceBinaries = cleaned
		} else {
			cfg.ServiceBinaries = nil
		}
	} else {
		cfg.ServiceBinaries = nil
	}
	normalizeConfigV6(&cfg)
	return cfg
}

// Save writes config.json in canonical schemaVersion 6 format atomically via temp file, fsync, and rename.
func Save(p Paths, cfg Config) error {
	if err := p.EnsureDirs(); err != nil {
		return err
	}
	cfg = Normalize(cfg, p)
	data, err := marshalConfigV6(cfg)
	if err != nil {
		return err
	}
	if err := fsutil.WriteAtomicTemp(filepath.Dir(p.ConfigFile), "config-*.tmp", p.ConfigFile, data, 0o600); err != nil {
		return fmt.Errorf("commit config: %w", err)
	}
	return nil
}

// ProjectManifest represents an optional per-project .dev0.json file checked into a repo.
type ProjectManifest struct {
	Name       string            `json:"name,omitempty"`
	Domain     string            `json:"domain,omitempty"`
	Runtime    string            `json:"runtime,omitempty"`
	PHPVersion string            `json:"phpVersion,omitempty"`
	Editor     string            `json:"editor,omitempty"`
	ProxyPort  int               `json:"proxyPort,omitempty"`
	DocRoot    string            `json:"docRoot,omitempty"`
	Services   []string          `json:"services,omitempty"`
	Watchers   []WatcherSpec     `json:"watchers,omitempty"`
	LogFiles   []string          `json:"logFiles,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Hooks      map[string]string `json:"hooks,omitempty"`
}

// WatcherSpec defines a per-site background command (queue:work, vite dev, air, etc.).
type WatcherSpec struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	WorkDir   string `json:"workDir,omitempty"`
	AutoStart bool   `json:"autoStart,omitempty"`
}

// LoadProjectManifest loads <projectDir>\.dev0.json if present.
func LoadProjectManifest(projectDir string) (*ProjectManifest, error) {
	path := filepath.Join(projectDir, ".dev0.json")
	data, err := fsutil.ReadFileCapped(path, maxConfigFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read project manifest %s: %w", path, err)
	}
	var m ProjectManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse project manifest %s: %w", path, err)
	}
	return &m, nil
}

// Clone returns a deep copy of c so callers cannot mutate shared slices or maps.
func (c Config) Clone() Config {
	out := c
	if c.WWWRoots != nil {
		out.WWWRoots = slices.Clone(c.WWWRoots)
	}
	if c.EnabledModules != nil {
		out.EnabledModules = slices.Clone(c.EnabledModules)
	}
	if c.DisabledModules != nil {
		out.DisabledModules = slices.Clone(c.DisabledModules)
	}
	if c.CustomEditors != nil {
		out.CustomEditors = make([]EditorConfig, len(c.CustomEditors))
		for i, ed := range c.CustomEditors {
			if ed.Args != nil {
				ed.Args = slices.Clone(ed.Args)
			}
			out.CustomEditors[i] = ed
		}
	}
	if c.Profiles != nil {
		out.Profiles = make([]StackProfile, len(c.Profiles))
		for i, p := range c.Profiles {
			if p.EnabledServices != nil {
				p.EnabledServices = slices.Clone(p.EnabledServices)
			}
			if p.ServicePorts != nil {
				p.ServicePorts = make(map[string]int, len(c.Profiles[i].ServicePorts))
				for k, v := range c.Profiles[i].ServicePorts {
					p.ServicePorts[k] = v
				}
			}
			out.Profiles[i] = p
		}
	}
	if c.Keybindings != nil {
		out.Keybindings = make(map[string]string, len(c.Keybindings))
		for k, v := range c.Keybindings {
			out.Keybindings[k] = v
		}
	}
	if c.Hooks != nil {
		out.Hooks = make(map[string]string, len(c.Hooks))
		for k, v := range c.Hooks {
			out.Hooks[k] = v
		}
	}
	if c.ServicePorts != nil {
		out.ServicePorts = make(map[string]int, len(c.ServicePorts))
		for k, v := range c.ServicePorts {
			out.ServicePorts[k] = v
		}
	}
	if c.ServiceBinaries != nil {
		out.ServiceBinaries = make(map[string]string, len(c.ServiceBinaries))
		for k, v := range c.ServiceBinaries {
			out.ServiceBinaries[k] = v
		}
	}
	if c.SiteNodeVersions != nil {
		out.SiteNodeVersions = make(map[string]string, len(c.SiteNodeVersions))
		for k, v := range c.SiteNodeVersions {
			out.SiteNodeVersions[k] = v
		}
	}
	return out
}
