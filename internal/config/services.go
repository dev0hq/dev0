package config

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxServiceManifestBytes = 512 << 10 // 512 KiB per manifest
	maxServiceManifestFiles = 200
)

var (
	serviceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	blockedEnvKeys   = map[string]struct{}{
		"PATH":             {},
		"COMSPEC":          {},
		"PATHEXT":          {},
		"SYSTEMROOT":       {},
		"WINDIR":           {},
		"APPDATA":          {},
		"USERPROFILE":      {},
		"HOME":             {},
		"PHPRC":            {},
		"PHP_INI_SCAN_DIR": {},
	}
)

// ServiceManifest declares a managed local service so new daemons (Caddy, Meilisearch,
// MinIO, MongoDB, etc.) can be added by dropping a single JSON file in services.d/.
type ServiceManifest struct {
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Category       string            `json:"category"` // web, runtime, database, cache, mail, search, custom
	BinaryNames    []string          `json:"binaryNames"`
	DetectGlobs    []string          `json:"detectGlobs,omitempty"`
	DefaultPorts   []int             `json:"defaultPorts"`
	ArgsTemplate   []string          `json:"argsTemplate,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	LogPaths       []string          `json:"logPaths,omitempty"`
	HealthProbe    string            `json:"healthProbe,omitempty"` // tcp:<port> or http:<url>
	DownloadURL    string            `json:"downloadUrl,omitempty"`
	DownloadSHA256 string            `json:"downloadSha256,omitempty"`
	Version        string            `json:"version,omitempty"`
	Enabled        bool              `json:"enabled"`
	BuiltIn        bool              `json:"builtIn"`
}

// BuiltInServices returns the 6 Phase 1 manifests shipped with dev0.
func BuiltInServices() []ServiceManifest {
	return []ServiceManifest{
		{
			ID:           "nginx",
			Name:         "Nginx",
			Category:     "web",
			BinaryNames:  []string{"nginx.exe"},
			DetectGlobs:  []string{`C:\laragon\bin\nginx\*\nginx.exe`, `D:\laragon\bin\nginx\*\nginx.exe`},
			DefaultPorts: []int{80, 443},
			ArgsTemplate: []string{"-p", "{{.ConfigDir}}", "-c", "{{.ConfigFile}}"},
			LogPaths:     []string{"{{.LogsDir}}/nginx-error.log", "{{.LogsDir}}/nginx-access.log"},
			HealthProbe:  "tcp:80",
			Version:      "1.27",
			Enabled:      true,
			BuiltIn:      true,
		},
		{
			ID:           "php",
			Name:         "PHP-CGI / FPM",
			Category:     "runtime",
			BinaryNames:  []string{"php-cgi.exe", "php.exe"},
			DetectGlobs:  []string{`C:\laragon\bin\php\*\php-cgi.exe`, `D:\laragon\bin\php\*\php-cgi.exe`},
			DefaultPorts: []int{9000},
			ArgsTemplate: []string{"-b", "127.0.0.1:{{.Port}}"},
			LogPaths:     []string{"{{.LogsDir}}/php-error.log"},
			HealthProbe:  "tcp:9000",
			Version:      "8.3",
			Enabled:      true,
			BuiltIn:      true,
		},
		{
			ID:           "mysql",
			Name:         "MySQL / MariaDB",
			Category:     "database",
			BinaryNames:  []string{"mysqld.exe", "mariadbd.exe"},
			DetectGlobs:  []string{`C:\laragon\bin\mysql\*\bin\mysqld.exe`, `D:\laragon\bin\mysql\*\bin\mysqld.exe`},
			DefaultPorts: []int{3306},
			ArgsTemplate: []string{"--bind-address=127.0.0.1", "--port={{.Port}}", "--console"},
			LogPaths:     []string{"{{.LogsDir}}/mysql-error.log"},
			HealthProbe:  "tcp:3306",
			Version:      "8.4",
			Enabled:      true,
			BuiltIn:      true,
		},
		{
			ID:           "postgres",
			Name:         "PostgreSQL",
			Category:     "database",
			BinaryNames:  []string{"postgres.exe"},
			DetectGlobs:  []string{`C:\Program Files\PostgreSQL\*\bin\postgres.exe`},
			DefaultPorts: []int{5432},
			ArgsTemplate: []string{"-D", "{{.DataDir}}", "-p", "{{.Port}}", "-h", "127.0.0.1"},
			LogPaths:     []string{"{{.LogsDir}}/postgres.log"},
			HealthProbe:  "tcp:5432",
			Version:      "17",
			Enabled:      true,
			BuiltIn:      true,
		},
		{
			ID:           "redis",
			Name:         "Redis",
			Category:     "cache",
			BinaryNames:  []string{"redis-server.exe"},
			DetectGlobs:  []string{`C:\laragon\bin\redis\*\redis-server.exe`, `D:\laragon\bin\redis\*\redis-server.exe`},
			DefaultPorts: []int{6379},
			ArgsTemplate: []string{"--bind", "127.0.0.1", "--port", "{{.Port}}"},
			LogPaths:     []string{"{{.LogsDir}}/redis.log"},
			HealthProbe:  "tcp:6379",
			Version:      "7.4",
			Enabled:      true,
			BuiltIn:      true,
		},
		{
			ID:           "mailpit",
			Name:         "Mailpit",
			Category:     "mail",
			BinaryNames:  []string{"mailpit.exe"},
			DetectGlobs:  []string{},
			DefaultPorts: []int{8025, 1025},
			ArgsTemplate: []string{"--listen", "127.0.0.1:8025", "--smtp", "127.0.0.1:1025"},
			LogPaths:     []string{"{{.LogsDir}}/mailpit.log"},
			HealthProbe:  "http:http://127.0.0.1:8025/api/v1/messages",
			Version:      "1.21",
			Enabled:      true,
			BuiltIn:      true,
		},
	}
}

// Validate checks required manifest fields and prevents path-unsafe or dangerous overrides.
func (m ServiceManifest) Validate() error {
	if !serviceIDPattern.MatchString(m.ID) {
		return fmt.Errorf("invalid service id %q (use lowercase alphanumeric, hyphen, underscore)", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("service %q missing name", m.ID)
	}
	if len(m.BinaryNames) == 0 {
		return fmt.Errorf("service %q missing binaryNames", m.ID)
	}
	for _, bin := range m.BinaryNames {
		trimmed := strings.TrimSpace(bin)
		if trimmed == "" || strings.ContainsAny(trimmed, `/\`) || strings.Contains(trimmed, "..") || hasControlChars(trimmed) {
			return fmt.Errorf("service %q has invalid binaryName %q", m.ID, bin)
		}
	}
	for _, glob := range m.DetectGlobs {
		trimmed := strings.TrimSpace(glob)
		if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
			return fmt.Errorf("service %q has disallowed UNC detectGlob %q", m.ID, glob)
		}
		if hasControlChars(trimmed) {
			return fmt.Errorf("service %q has invalid detectGlob %q", m.ID, glob)
		}
	}
	for _, port := range m.DefaultPorts {
		if port < 1 || port > 65535 {
			return fmt.Errorf("service %q has invalid port %d", m.ID, port)
		}
	}
	for key, val := range m.Env {
		upper := strings.ToUpper(strings.TrimSpace(key))
		if upper == "" || hasControlChars(key) || hasControlChars(val) {
			return fmt.Errorf("service %q has invalid env entry %q", m.ID, key)
		}
		if _, blocked := blockedEnvKeys[upper]; blocked || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			return fmt.Errorf("service %q cannot override env key %q", m.ID, key)
		}
	}
	if err := validateHealthProbe(m.HealthProbe); err != nil {
		return fmt.Errorf("service %q: %w", m.ID, err)
	}
	return nil
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validateHealthProbe(probe string) error {
	clean := strings.TrimSpace(probe)
	if clean == "" {
		return nil
	}
	switch {
	case strings.HasPrefix(clean, "tcp:"):
		portStr := strings.TrimPrefix(clean, "tcp:")
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid tcp healthProbe %q", probe)
		}
		return nil
	case strings.HasPrefix(clean, "http:"):
		rawURL := strings.TrimPrefix(clean, "http:")
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return fmt.Errorf("invalid http healthProbe %q", probe)
		}
		host := strings.TrimSpace(u.Hostname())
		if host == "" {
			return fmt.Errorf("http healthProbe %q missing host", probe)
		}
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.IsLoopback() || ip.Zone() != "" {
			return fmt.Errorf("http healthProbe %q must target loopback", probe)
		}
		return nil
	default:
		return fmt.Errorf("unsupported healthProbe %q", probe)
	}
}

// LoadServiceManifests merges built-in manifests with custom *.json manifests placed inside
// servicesDir. Validated overrides of built-in service IDs are supported (partial JSON overlays
// the built-in defaults while preserving validation guardrails), and symlink files are skipped.
func LoadServiceManifests(servicesDir string) ([]ServiceManifest, error) {
	byID := make(map[string]ServiceManifest)
	builtInIDs := make(map[string]struct{})
	order := make([]string, 0, 12)
	for _, m := range BuiltInServices() {
		byID[m.ID] = m
		builtInIDs[m.ID] = struct{}{}
		order = append(order, m.ID)
	}

	entries, err := os.ReadDir(servicesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return builtSorted(byID, order), nil
		}
		return nil, fmt.Errorf("read services.d dir %s: %w", servicesDir, err)
	}

	var userFiles []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
			continue
		}
		userFiles = append(userFiles, entry.Name())
	}

	sort.Strings(userFiles)
	if len(userFiles) > maxServiceManifestFiles {
		return nil, fmt.Errorf("too many service manifests in %s (max %d)", servicesDir, maxServiceManifestFiles)
	}

	for _, name := range userFiles {
		fullPath := filepath.Join(servicesDir, name)
		info, err := os.Lstat(fullPath)
		if err != nil {
			return nil, fmt.Errorf("stat service manifest %s: %w", name, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		data, err := fsutil.ReadFileCapped(fullPath, maxServiceManifestBytes)
		if err != nil {
			return nil, fmt.Errorf("read service manifest %s: %w", name, err)
		}
		var peek struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(data, &peek); err != nil {
			return nil, fmt.Errorf("parse service manifest %s: %w", name, err)
		}
		_, isBuiltIn := builtInIDs[peek.ID]
		var custom ServiceManifest
		if isBuiltIn {
			custom = cloneServiceManifest(byID[peek.ID])
		}
		if err := json.Unmarshal(data, &custom); err != nil {
			return nil, fmt.Errorf("parse service manifest %s: %w", name, err)
		}
		custom.ID = peek.ID
		custom.BuiltIn = isBuiltIn
		if err := custom.Validate(); err != nil {
			return nil, fmt.Errorf("validate service manifest %s: %w", name, err)
		}
		if _, exists := byID[custom.ID]; !exists {
			order = append(order, custom.ID)
		}
		byID[custom.ID] = custom
	}

	return builtSorted(byID, order), nil
}

func cloneServiceManifest(m ServiceManifest) ServiceManifest {
	out := m
	if m.BinaryNames != nil {
		out.BinaryNames = append([]string(nil), m.BinaryNames...)
	}
	if m.DetectGlobs != nil {
		out.DetectGlobs = append([]string(nil), m.DetectGlobs...)
	}
	if m.DefaultPorts != nil {
		out.DefaultPorts = append([]int(nil), m.DefaultPorts...)
	}
	if m.ArgsTemplate != nil {
		out.ArgsTemplate = append([]string(nil), m.ArgsTemplate...)
	}
	if m.LogPaths != nil {
		out.LogPaths = append([]string(nil), m.LogPaths...)
	}
	if m.Env != nil {
		out.Env = make(map[string]string, len(m.Env))
		for k, v := range m.Env {
			out.Env[k] = v
		}
	}
	return out
}

func builtSorted(byID map[string]ServiceManifest, order []string) []ServiceManifest {
	out := make([]ServiceManifest, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}
