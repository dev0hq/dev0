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
	// WorkspaceSchemaVersionV5 is retained solely for deprecation checks (retired in v10.0.0).
	WorkspaceSchemaVersionV5 = 5
	// WorkspaceSchemaVersionMin is the minimum supported schema version for .dev0.json manifests in v12.0.x.
	WorkspaceSchemaVersionMin = 8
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
	return fmt.Errorf("workspace manifest v%d is no longer supported in v12.0.x; upgrade via v11.x first", displayVer)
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

// WorkspaceTask defines a named project task command inside .dev0.json.
type WorkspaceTask struct {
	Name        string `json:"name"`
	Command     string `json:"command"`
	WorkDir     string `json:"workDir,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceRoute defines a local reverse-proxy route rule inside .dev0.json.
type WorkspaceRoute struct {
	Path        string `json:"path"`
	Target      string `json:"target,omitempty"`
	ProxyPass   string `json:"proxyPass,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceRemote declares an optional remote devbox binding inside .dev0.json.
type WorkspaceRemote struct {
	Devbox    string `json:"devbox,omitempty"`
	SSHHostID string `json:"sshHostId,omitempty"`
	Host      string `json:"host,omitempty"`
	WorkDir   string `json:"workDir,omitempty"`
	AutoUse   bool   `json:"autoUse,omitempty"`
}

// WorkspaceProxy declares optional reverse-proxy settings inside .dev0.json.
type WorkspaceProxy struct {
	Engine         string `json:"engine,omitempty"` // native | nginx | caddy | apache
	HTTPPort       int    `json:"httpPort,omitempty"`
	HTTPSPort      int    `json:"httpsPort,omitempty"`
	TrafficCapture bool   `json:"trafficCapture,omitempty"`
}

type workspaceBaseFields struct {
	Name      string
	Domain    string
	Runtime   string
	Editor    string
	ProxyPort int
	DocRoot   string
	Runtimes  WorkspaceRuntimes
	Services  []string
	Watchers  []WatcherSpec
	Tasks     []WorkspaceTask
	Database  *WorkspaceDatabase
	Env       map[string]string
	Routes    []WorkspaceRoute
	Hooks     map[string]string
	LogFiles  []string
	Remote    *WorkspaceRemote
	Proxy     *WorkspaceProxy
}

func validateWorkspaceBase(b workspaceBaseFields) error {
	if hasControlChars(b.Name) || hasControlChars(b.Runtime) || hasControlChars(b.Editor) {
		return errors.New("workspace manifest contains control characters")
	}
	if err := validateWorkspaceDomain(b.Domain); err != nil {
		return err
	}
	if b.ProxyPort != 0 && (b.ProxyPort < 1 || b.ProxyPort > 65535) {
		return fmt.Errorf("invalid workspace proxyPort %d", b.ProxyPort)
	}
	if err := validateRelativeWorkspacePath("docRoot", b.DocRoot); err != nil {
		return err
	}
	if err := validateWorkspaceRuntimes(b.Runtimes); err != nil {
		return err
	}
	for _, svc := range b.Services {
		trimmed := strings.TrimSpace(svc)
		if !serviceIDPattern.MatchString(strings.ToLower(trimmed)) {
			return fmt.Errorf("invalid workspace service id %q", svc)
		}
	}
	for i, w := range b.Watchers {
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
	for i, task := range b.Tasks {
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
	if err := validateWorkspaceDatabase(b.Database); err != nil {
		return err
	}
	if err := validateWorkspaceEnv(b.Env); err != nil {
		return err
	}
	for i, r := range b.Routes {
		p := strings.TrimSpace(r.Path)
		if p == "" || !strings.HasPrefix(p, "/") || hasControlChars(p) || hasControlChars(r.Target) || hasControlChars(r.ProxyPass) || hasControlChars(r.Description) {
			return fmt.Errorf("invalid workspace route at index %d", i)
		}
	}
	for k, v := range b.Hooks {
		if strings.TrimSpace(k) == "" || hasControlChars(k) || hasControlChars(v) {
			return fmt.Errorf("invalid workspace hook %q", k)
		}
	}
	for _, lf := range b.LogFiles {
		if strings.TrimSpace(lf) == "" {
			return errors.New("workspace logFiles entry cannot be empty")
		}
		if err := validateRelativeWorkspacePath("logFile", lf); err != nil {
			return err
		}
	}
	if err := validateWorkspaceRemote(b.Remote); err != nil {
		return err
	}
	return validateWorkspaceProxy(b.Proxy)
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

// ManifestSHA256 returns the lowercase hex SHA-256 digest of <projectDir>/.dev0.json.
func ManifestSHA256(projectDir string) (string, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return "", fmt.Errorf("hash workspace manifest: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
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
