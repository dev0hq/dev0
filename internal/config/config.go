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

const maxConfigFileBytes = 4 << 20 // 4 MiB

var tldPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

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

// StackProfile captures a switchable dev0 stack preset (PHP version, default editor, services).
type StackProfile struct {
	Name            string   `json:"name"`
	ActivePHP       string   `json:"activePhp,omitempty"`
	DefaultEditor   string   `json:"defaultEditor,omitempty"`
	EnabledServices []string `json:"enabledServices,omitempty"`
}

// Config is the user-editable global configuration persisted at %AppData%\dev0\config.json.
type Config struct {
	Theme                ThemeMode         `json:"theme"`
	AccentOverride       string            `json:"accentOverride,omitempty"`
	Density              Density           `json:"density"`
	FontSize             int               `json:"fontSize"`
	WWWRoots             []string          `json:"wwwRoots"`
	TLD                  string            `json:"tld"`
	BindAddress          string            `json:"bindAddress"`
	RuntimeDir           string            `json:"runtimeDir"`
	BackupDir            string            `json:"backupDir"`
	BackupRetention      int               `json:"backupRetention"`
	BackupSchedule       string            `json:"backupSchedule,omitempty"` // off | hourly | daily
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
	TranslucentBackdrop  bool              `json:"translucentBackdrop"`
	GlobalHotkey         string            `json:"globalHotkey,omitempty"`
	SafeModeDefault      bool              `json:"safeModeDefault"`
	EnabledModules       []string          `json:"enabledModules"`
	DisabledModules      []string          `json:"disabledModules"`
	Keybindings          map[string]string `json:"keybindings,omitempty"`
	Hooks                map[string]string `json:"hooks,omitempty"`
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
		Theme:                ThemeSystem,
		Density:              DensityComfortable,
		FontSize:             14,
		WWWRoots:             []string{defaultWWW},
		TLD:                  "test",
		BindAddress:          "127.0.0.1",
		RuntimeDir:           p.RuntimesDir,
		BackupDir:            p.BackupsDir,
		BackupRetention:      10,
		LaunchAtStartup:      false,
		StartMinimized:       false,
		AutoStartServices:    false,
		AutoStartTray:        false,
		MinimizeToTray:       true,
		NotificationsEnabled: true,
		AutoCheckUpdates:     false,
		TranslucentBackdrop:  false,
		GlobalHotkey:         "",
		SafeModeDefault:      true,
		EnabledModules:       slices.Clone(DefaultEnabledModules),
		DisabledModules:      []string{},
		Keybindings: map[string]string{
			"palette": "Ctrl+K",
			"logs":    "Ctrl+`",
			"refresh": "Ctrl+R",
		},
		Hooks: map[string]string{},
	}
}

// Load reads config.json layered over defaults. Missing config.json creates a default file.
func Load(p Paths) (Config, error) {
	if err := p.EnsureDirs(); err != nil {
		return Config{}, err
	}
	cfg := Defaults(p)
	data, err := fsutil.ReadFileCapped(p.ConfigFile, maxConfigFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if saveErr := Save(p, cfg); saveErr != nil {
				return Config{}, saveErr
			}
			return cfg, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", p.ConfigFile, err)
	}
	var rawKeys map[string]json.RawMessage
	_ = json.Unmarshal(data, &rawKeys)
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", p.ConfigFile, err)
	}
	_, hasDisabled := rawKeys["disabledModules"]
	_, hasEnabled := rawKeys["enabledModules"]
	if !hasDisabled && hasEnabled && len(cfg.EnabledModules) > 0 {
		enabledSet := make(map[string]bool, len(cfg.EnabledModules))
		for _, id := range cfg.EnabledModules {
			enabledSet[strings.TrimSpace(strings.ToLower(id))] = true
		}
		migrated := make([]string, 0)
		for _, defID := range DefaultEnabledModules {
			if defID != "settings" && !enabledSet[defID] {
				migrated = append(migrated, defID)
			}
		}
		cfg.DisabledModules = migrated
	}
	cfg = Normalize(cfg, p)
	return cfg, nil
}

// Normalize enforces safe defaults and valid bounds on user-edited config values.
func Normalize(cfg Config, p Paths) Config {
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
	return cfg
}

// Save writes config.json atomically via temp file + rename.
func Save(p Paths, cfg Config) error {
	if err := p.EnsureDirs(); err != nil {
		return err
	}
	cfg = Normalize(cfg, p)
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmpFile, err := os.CreateTemp(filepath.Dir(p.ConfigFile), "config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmp, p.ConfigFile); err != nil {
		return fmt.Errorf("commit config: %w", err)
	}
	cleanup = false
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
	return out
}
