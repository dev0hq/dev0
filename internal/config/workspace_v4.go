package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	// WorkspaceSchemaVersionV2 is retained solely for deprecation checks.
	WorkspaceSchemaVersionV2 = 2
	// WorkspaceSchemaVersionV3 is retained solely for deprecation checks.
	WorkspaceSchemaVersionV3 = 3
	// WorkspaceSchemaVersionV4 is the minimum supported schema version for .dev0.json manifests in v8.0.x.
	WorkspaceSchemaVersionV4 = 4
	// WorkspaceManifestFilename is the per-project manifest filename checked into repositories.
	WorkspaceManifestFilename = ".dev0.json"
	maxWorkspaceManifestBytes = 512 << 10 // 512 KiB
)

// Compatibility type aliases retained so untouched subsystems compile cleanly.
type (
	WorkspaceRuntimesV2 = WorkspaceRuntimes
	WorkspaceDatabaseV2 = WorkspaceDatabase
	WorkspaceTaskV2     = WorkspaceTask
	WorkspaceRouteV2    = WorkspaceRoute
	WorkspaceRemoteV3   = WorkspaceRemote
	WorkspaceProxyV3    = WorkspaceProxy
)

func errWorkspaceLegacyUnsupported(version int) error {
	displayVer := version
	if displayVer <= 0 {
		displayVer = 1
	}
	return fmt.Errorf("workspace manifest v%d is no longer supported in v8.0.x; upgrade via v7.x first", displayVer)
}

// WorkspaceRuntimes declares desired local runtime versions for a workspace.
type WorkspaceRuntimes struct {
	PHP      string `json:"php,omitempty"`
	Node     string `json:"node,omitempty"`
	Composer string `json:"composer,omitempty"`
}

// WorkspaceDatabase declares a workspace database configuration.
type WorkspaceDatabase struct {
	Engine      string `json:"engine,omitempty"`
	Name        string `json:"name,omitempty"`
	SeedCommand string `json:"seedCommand,omitempty"`
}

// WorkspaceTask defines a named project task command inside .dev0.json v4.
type WorkspaceTask struct {
	Name        string `json:"name"`
	Command     string `json:"command"`
	WorkDir     string `json:"workDir,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceRoute defines a local reverse-proxy route rule inside .dev0.json v4.
type WorkspaceRoute struct {
	Path        string `json:"path"`
	Target      string `json:"target,omitempty"`
	ProxyPass   string `json:"proxyPass,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceRemote declares an optional remote devbox binding inside .dev0.json v4.
type WorkspaceRemote struct {
	Devbox    string `json:"devbox,omitempty"`
	SSHHostID string `json:"sshHostId,omitempty"`
	Host      string `json:"host,omitempty"`
	WorkDir   string `json:"workDir,omitempty"`
	AutoUse   bool   `json:"autoUse,omitempty"`
}

// WorkspaceProxy declares optional reverse-proxy settings inside .dev0.json v4.
type WorkspaceProxy struct {
	Engine         string `json:"engine,omitempty"` // native | nginx | caddy | apache
	HTTPPort       int    `json:"httpPort,omitempty"`
	HTTPSPort      int    `json:"httpsPort,omitempty"`
	TrafficCapture bool   `json:"trafficCapture,omitempty"`
}

// WorkspaceManifestV4 is the declarative .dev0.json v4 workspace schema.
type WorkspaceManifestV4 struct {
	SchemaVersion int                `json:"schemaVersion"`
	Name          string             `json:"name,omitempty"`
	Domain        string             `json:"domain,omitempty"`
	Runtime       string             `json:"runtime,omitempty"`
	Editor        string             `json:"editor,omitempty"`
	ProxyPort     int                `json:"proxyPort,omitempty"`
	DocRoot       string             `json:"docRoot,omitempty"`
	Runtimes      WorkspaceRuntimes  `json:"runtimes,omitempty"`
	Services      []string           `json:"services,omitempty"`
	Watchers      []WatcherSpec      `json:"watchers,omitempty"`
	Tasks         []WorkspaceTask    `json:"tasks,omitempty"`
	Database      *WorkspaceDatabase `json:"database,omitempty"`
	Env           map[string]string  `json:"env,omitempty"`
	Routes        []WorkspaceRoute   `json:"routes,omitempty"`
	Hooks         map[string]string  `json:"hooks,omitempty"`
	LogFiles      []string           `json:"logFiles,omitempty"`
	Remote        *WorkspaceRemote   `json:"remote,omitempty"`
	Proxy         *WorkspaceProxy    `json:"proxy,omitempty"`
}

// Validate checks WorkspaceManifestV4 fields for schema compliance and path/env safety.
func (m WorkspaceManifestV4) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV4 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV4)
	}
	if hasControlChars(m.Name) || hasControlChars(m.Runtime) || hasControlChars(m.Editor) {
		return errors.New("workspace manifest contains control characters")
	}
	if err := validateWorkspaceDomain(m.Domain); err != nil {
		return err
	}
	if m.ProxyPort != 0 && (m.ProxyPort < 1 || m.ProxyPort > 65535) {
		return fmt.Errorf("invalid workspace proxyPort %d", m.ProxyPort)
	}
	if err := validateRelativeWorkspacePath("docRoot", m.DocRoot); err != nil {
		return err
	}
	if err := validateWorkspaceRuntimes(m.Runtimes); err != nil {
		return err
	}
	for _, svc := range m.Services {
		trimmed := strings.TrimSpace(svc)
		if !serviceIDPattern.MatchString(strings.ToLower(trimmed)) {
			return fmt.Errorf("invalid workspace service id %q", svc)
		}
	}
	for i, w := range m.Watchers {
		if strings.TrimSpace(w.Name) == "" || strings.TrimSpace(w.Command) == "" {
			return fmt.Errorf("watcher %d missing name or command", i)
		}
		if hasControlChars(w.Name) || hasControlChars(w.Command) {
			return fmt.Errorf("watcher %q contains control characters", w.Name)
		}
		if err := validateRelativeWorkspacePath("watcher workDir", w.WorkDir); err != nil {
			return err
		}
	}
	for i, task := range m.Tasks {
		if strings.TrimSpace(task.Name) == "" || strings.TrimSpace(task.Command) == "" {
			return fmt.Errorf("task %d missing name or command", i)
		}
		if hasControlChars(task.Name) || hasControlChars(task.Command) || hasControlChars(task.Description) {
			return fmt.Errorf("task %q contains control characters", task.Name)
		}
		if err := validateRelativeWorkspacePath("task workDir", task.WorkDir); err != nil {
			return err
		}
	}
	if err := validateWorkspaceDatabase(m.Database); err != nil {
		return err
	}
	if err := validateWorkspaceEnv(m.Env); err != nil {
		return err
	}
	for i, r := range m.Routes {
		p := strings.TrimSpace(r.Path)
		if p == "" || !strings.HasPrefix(p, "/") || hasControlChars(p) || hasControlChars(r.Target) || hasControlChars(r.ProxyPass) || hasControlChars(r.Description) {
			return fmt.Errorf("invalid workspace route at index %d", i)
		}
	}
	for k, v := range m.Hooks {
		if strings.TrimSpace(k) == "" || hasControlChars(k) || hasControlChars(v) {
			return fmt.Errorf("invalid workspace hook %q", k)
		}
	}
	for _, lf := range m.LogFiles {
		if strings.TrimSpace(lf) == "" {
			return errors.New("workspace logFiles entry cannot be empty")
		}
		if err := validateRelativeWorkspacePath("logFile", lf); err != nil {
			return err
		}
	}
	if err := validateWorkspaceRemote(m.Remote); err != nil {
		return err
	}
	if err := validateWorkspaceProxy(m.Proxy); err != nil {
		return err
	}
	return nil
}

func validateWorkspaceDomain(domain string) error {
	trimmed := strings.TrimSpace(domain)
	if trimmed == "" {
		return nil
	}
	if hasControlChars(trimmed) || strings.ContainsAny(trimmed, " \t/\\") || strings.Contains(trimmed, "..") {
		return fmt.Errorf("invalid workspace domain %q", domain)
	}
	return nil
}

func validateWorkspaceRuntimes(rt WorkspaceRuntimes) error {
	for label, val := range map[string]string{
		"php":      rt.PHP,
		"node":     rt.Node,
		"composer": rt.Composer,
	} {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" {
			continue
		}
		if hasControlChars(trimmed) || strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
			return fmt.Errorf("invalid workspace runtime %s version %q", label, val)
		}
	}
	return nil
}

func validateWorkspaceDatabase(db *WorkspaceDatabase) error {
	if db == nil {
		return nil
	}
	if hasControlChars(db.Engine) || hasControlChars(db.Name) || hasControlChars(db.SeedCommand) {
		return errors.New("workspace database config contains control characters")
	}
	engine := strings.ToLower(strings.TrimSpace(db.Engine))
	if engine != "" {
		switch engine {
		case "mysql", "mariadb", "postgres", "postgresql", "sqlite", "sqlite3":
		default:
			return fmt.Errorf("unsupported workspace database engine %q", db.Engine)
		}
	}
	if name := strings.TrimSpace(db.Name); name != "" && (strings.Contains(name, "..") || strings.ContainsAny(name, `/\`)) && engine != "sqlite" && engine != "sqlite3" {
		return fmt.Errorf("invalid workspace database name %q", db.Name)
	}
	return nil
}

func validateWorkspaceEnv(env map[string]string) error {
	for key, val := range env {
		upper := strings.ToUpper(strings.TrimSpace(key))
		if upper == "" || hasControlChars(key) || hasControlChars(val) {
			return fmt.Errorf("invalid workspace env entry %q", key)
		}
		if _, blocked := blockedEnvKeys[upper]; blocked || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "DYLD_") {
			return fmt.Errorf("workspace manifest cannot override env key %q", key)
		}
	}
	return nil
}

func validateRelativeWorkspacePath(label, p string) error {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return nil
	}
	if hasControlChars(trimmed) {
		return fmt.Errorf("workspace %s contains control characters", label)
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, `//`) {
		return fmt.Errorf("workspace %s cannot be a network path", label)
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return fmt.Errorf("workspace %s must be relative", label)
	}
	if len(trimmed) >= 2 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' {
		return fmt.Errorf("workspace %s must be relative", label)
	}
	slash := strings.ReplaceAll(trimmed, `\`, "/")
	for _, part := range strings.Split(slash, "/") {
		if part == ".." {
			return fmt.Errorf("workspace %s cannot contain parent traversal", label)
		}
	}
	return nil
}

func validateWorkspaceRemote(r *WorkspaceRemote) error {
	if r == nil {
		return nil
	}
	if hasControlChars(r.Devbox) || hasControlChars(r.SSHHostID) || hasControlChars(r.Host) || hasControlChars(r.WorkDir) {
		return errors.New("workspace remote config contains control characters")
	}
	if host := strings.TrimSpace(r.Host); host != "" {
		if strings.ContainsAny(host, " \t/\\") || strings.Contains(host, "..") {
			return fmt.Errorf("invalid workspace remote host %q", r.Host)
		}
	}
	if wd := strings.TrimSpace(r.WorkDir); wd != "" {
		if strings.HasPrefix(wd, `\\`) || strings.HasPrefix(wd, `//`) {
			return errors.New("workspace remote workDir cannot be a network path")
		}
		slash := strings.ReplaceAll(wd, `\`, "/")
		for _, part := range strings.Split(slash, "/") {
			if part == ".." {
				return errors.New("workspace remote workDir cannot contain parent traversal")
			}
		}
	}
	return nil
}

func validateWorkspaceProxy(p *WorkspaceProxy) error {
	if p == nil {
		return nil
	}
	if pe := strings.ToLower(strings.TrimSpace(p.Engine)); pe != "" && pe != "nginx" && pe != "caddy" && pe != "apache" && pe != "native" {
		return fmt.Errorf("invalid workspace proxy engine %q (use nginx, caddy, apache, or native)", p.Engine)
	}
	if p.HTTPPort != 0 && (p.HTTPPort < 1 || p.HTTPPort > 65535) {
		return fmt.Errorf("invalid workspace proxy httpPort %d", p.HTTPPort)
	}
	if p.HTTPSPort != 0 && (p.HTTPSPort < 1 || p.HTTPSPort > 65535) {
		return fmt.Errorf("invalid workspace proxy httpsPort %d", p.HTTPSPort)
	}
	return nil
}

func peekWorkspaceSchemaVersion(data []byte) (int, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return 0, fmt.Errorf("invalid workspace manifest json: %w", err)
	}
	if raw == nil {
		return 0, errors.New("workspace manifest must be a json object")
	}
	verRaw, ok := raw["schemaVersion"]
	if !ok {
		return 0, nil
	}
	trimmed := strings.TrimSpace(string(verRaw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil
	}
	var version int
	if err := json.Unmarshal(verRaw, &version); err != nil {
		return 0, fmt.Errorf("invalid workspace schemaVersion: %w", err)
	}
	return version, nil
}

// ParseWorkspaceManifest decodes raw .dev0.json bytes as v4, rejecting legacy manifests below v4
// and rejecting schemaVersion > 4 or < 0.
func ParseWorkspaceManifest(data []byte) (*WorkspaceManifestV4, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version < WorkspaceSchemaVersionV4 {
		return nil, false, errWorkspaceLegacyUnsupported(version)
	}
	if version > WorkspaceSchemaVersionV4 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV4)
	}
	var m WorkspaceManifestV4
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, false, fmt.Errorf("parse workspace manifest v4: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, false, fmt.Errorf("validate workspace manifest v4: %w", err)
	}
	return &m, false, nil
}

func readWorkspaceManifestBytes(projectDir string) ([]byte, error) {
	path := filepath.Join(projectDir, WorkspaceManifestFilename)
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("refusing to read symlinked .dev0.json")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New(".dev0.json must be a regular file")
	}
	return fsutil.ReadFileCapped(path, maxWorkspaceManifestBytes)
}

// LoadWorkspaceManifest loads <projectDir>/.dev0.json if present, projecting v5/v6/v7 manifests
// onto WorkspaceManifestV4 for subsystems still consuming the v4 struct.
// Legacy manifests below v4 are rejected. Missing files return (nil, false, nil).
func LoadWorkspaceManifest(projectDir string) (*WorkspaceManifestV4, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version > WorkspaceSchemaVersionV4 && version <= WorkspaceSchemaVersionV7 {
		m7, _, err := ParseWorkspaceManifestV7(data)
		if err != nil {
			return nil, false, err
		}
		return m7.ToV6().ToV5().ToV4(), false, nil
	}
	return ParseWorkspaceManifest(data)
}

// ManifestSHA256 returns the lowercase hex SHA-256 digest of <projectDir>/.dev0.json.
func ManifestSHA256(projectDir string) (string, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return "", fmt.Errorf("hash workspace manifest: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// MigrateWorkspaceFile upgrades a v2/v3 <projectDir>/.dev0.json to canonical v4 JSON atomically,
// writing a timestamped legacy backup first. Already-v4 manifests are left untouched.
func MigrateWorkspaceFile(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifest(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v4: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v4-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}

func workspaceLegacyBackupPath(projectDir string, version int) string {
	base := filepath.Join(projectDir, fmt.Sprintf(".dev0.v%d", version))
	raw := fsutil.UniqueBackupPath(base)
	suffix := strings.TrimPrefix(raw, base+".bak-")
	cand := filepath.Join(projectDir, fmt.Sprintf(".dev0.v%d.%s.bak.json", version, suffix))
	if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	for i := 1; i < 1000; i++ {
		alt := filepath.Join(projectDir, fmt.Sprintf(".dev0.v%d.%s-%d.bak.json", version, suffix, i))
		if _, err := os.Stat(alt); errors.Is(err, os.ErrNotExist) {
			return alt
		}
	}
	return filepath.Join(projectDir, fmt.Sprintf(".dev0.v%d.%s-%d.bak.json", version, suffix, time.Now().UnixNano()))
}
