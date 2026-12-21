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

// WorkspaceSchemaVersionV3 is the current schema version for declarative .dev0.json manifests.
const WorkspaceSchemaVersionV3 = 3

const errWorkspaceV1Unsupported = "workspace manifest v1 is no longer supported in v3.0.0; upgrade through v2.5.x first"

// WorkspaceRemoteV3 declares an optional remote devbox binding inside .dev0.json v3.
type WorkspaceRemoteV3 struct {
	Devbox  string `json:"devbox,omitempty"`
	Host    string `json:"host,omitempty"`
	WorkDir string `json:"workDir,omitempty"`
	AutoUse bool   `json:"autoUse,omitempty"`
}

// WorkspaceProxyV3 declares optional reverse-proxy settings inside .dev0.json v3.
type WorkspaceProxyV3 struct {
	Engine         string `json:"engine,omitempty"` // nginx | caddy | apache | native
	HTTPPort       int    `json:"httpPort,omitempty"`
	HTTPSPort      int    `json:"httpsPort,omitempty"`
	TrafficCapture bool   `json:"trafficCapture,omitempty"`
}

// WorkspaceManifestV3 is the declarative .dev0.json v3 workspace schema.
type WorkspaceManifestV3 struct {
	SchemaVersion int                  `json:"schemaVersion"`
	Name          string               `json:"name,omitempty"`
	Domain        string               `json:"domain,omitempty"`
	Runtime       string               `json:"runtime,omitempty"`
	Editor        string               `json:"editor,omitempty"`
	ProxyPort     int                  `json:"proxyPort,omitempty"`
	DocRoot       string               `json:"docRoot,omitempty"`
	Runtimes      WorkspaceRuntimesV2  `json:"runtimes,omitempty"`
	Services      []string             `json:"services,omitempty"`
	Watchers      []WatcherSpec        `json:"watchers,omitempty"`
	Tasks         []WorkspaceTaskV2    `json:"tasks,omitempty"`
	Database      *WorkspaceDatabaseV2 `json:"database,omitempty"`
	Env           map[string]string    `json:"env,omitempty"`
	Routes        []WorkspaceRouteV2   `json:"routes,omitempty"`
	Hooks         map[string]string    `json:"hooks,omitempty"`
	LogFiles      []string             `json:"logFiles,omitempty"`
	Remote        *WorkspaceRemoteV3   `json:"remote,omitempty"`
	Proxy         *WorkspaceProxyV3    `json:"proxy,omitempty"`
}

// AdaptWorkspaceManifestV2 converts a v2 WorkspaceManifestV2 into WorkspaceManifestV3.
func AdaptWorkspaceManifestV2(v2 WorkspaceManifestV2) *WorkspaceManifestV3 {
	out := &WorkspaceManifestV3{
		SchemaVersion: WorkspaceSchemaVersionV3,
		Name:          v2.Name,
		Domain:        v2.Domain,
		Runtime:       v2.Runtime,
		Editor:        v2.Editor,
		ProxyPort:     v2.ProxyPort,
		DocRoot:       v2.DocRoot,
		Runtimes:      v2.Runtimes,
	}
	if v2.Services != nil {
		out.Services = append([]string(nil), v2.Services...)
	}
	if v2.Watchers != nil {
		out.Watchers = append([]WatcherSpec(nil), v2.Watchers...)
	}
	if v2.Tasks != nil {
		out.Tasks = append([]WorkspaceTaskV2(nil), v2.Tasks...)
	}
	if v2.Database != nil {
		dbCopy := *v2.Database
		out.Database = &dbCopy
	}
	if v2.Env != nil {
		out.Env = make(map[string]string, len(v2.Env))
		for k, v := range v2.Env {
			out.Env[k] = v
		}
	}
	if v2.Routes != nil {
		out.Routes = append([]WorkspaceRouteV2(nil), v2.Routes...)
	}
	if v2.Hooks != nil {
		out.Hooks = make(map[string]string, len(v2.Hooks))
		for k, v := range v2.Hooks {
			out.Hooks[k] = v
		}
	}
	if v2.LogFiles != nil {
		out.LogFiles = append([]string(nil), v2.LogFiles...)
	}
	return out
}

// Validate checks WorkspaceManifestV3 fields for schema compliance and path/env safety.
func (m WorkspaceManifestV3) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV3 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV3)
	}
	base := WorkspaceManifestV2{
		SchemaVersion: WorkspaceSchemaVersionV2,
		Name:          m.Name,
		Domain:        m.Domain,
		Runtime:       m.Runtime,
		Editor:        m.Editor,
		ProxyPort:     m.ProxyPort,
		DocRoot:       m.DocRoot,
		Runtimes:      m.Runtimes,
		Services:      m.Services,
		Watchers:      m.Watchers,
		Tasks:         m.Tasks,
		Database:      m.Database,
		Env:           m.Env,
		Routes:        m.Routes,
		Hooks:         m.Hooks,
		LogFiles:      m.LogFiles,
	}
	if err := base.Validate(); err != nil {
		return err
	}
	if err := validateWorkspaceRemote(m.Remote); err != nil {
		return err
	}
	if err := validateWorkspaceProxy(m.Proxy); err != nil {
		return err
	}
	return nil
}

func validateWorkspaceRemote(r *WorkspaceRemoteV3) error {
	if r == nil {
		return nil
	}
	if hasControlChars(r.Devbox) || hasControlChars(r.Host) || hasControlChars(r.WorkDir) {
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

func validateWorkspaceProxy(p *WorkspaceProxyV3) error {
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

// ParseWorkspaceManifest decodes raw .dev0.json bytes, adapting v2 manifests into v3
// (returning migratedFromV2=true), rejecting v1 manifests, and rejecting schemaVersion > 3 or < 0.
func ParseWorkspaceManifest(data []byte) (*WorkspaceManifestV3, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version < WorkspaceSchemaVersionV2 {
		return nil, false, errors.New(errWorkspaceV1Unsupported)
	}
	if version > WorkspaceSchemaVersionV3 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV3)
	}
	if version == WorkspaceSchemaVersionV3 {
		var m WorkspaceManifestV3
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v3: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v3: %w", err)
		}
		return &m, false, nil
	}
	var v2 WorkspaceManifestV2
	if err := json.Unmarshal(data, &v2); err != nil {
		return nil, false, fmt.Errorf("parse workspace manifest v2: %w", err)
	}
	adapted := AdaptWorkspaceManifestV2(v2)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest: %w", err)
	}
	return adapted, true, nil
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

// LoadWorkspaceManifest loads <projectDir>/.dev0.json if present, auto-adapting v2 manifests
// into WorkspaceManifestV3 (migratedFromV2=true), rejecting v1 manifests, and rejecting schemaVersion > 3.
// Missing files return (nil, false, nil).
func LoadWorkspaceManifest(projectDir string) (*WorkspaceManifestV3, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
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

// MigrateWorkspaceFile upgrades a v2 <projectDir>/.dev0.json to canonical v3 JSON atomically,
// writing a timestamped v2 backup first. Already-v3 manifests are left untouched.
func MigrateWorkspaceFile(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	manifest, migratedFromV2, err := ParseWorkspaceManifest(raw)
	if err != nil {
		return err
	}
	if !migratedFromV2 {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v3: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceV2BackupPath(projectDir)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v2-bak-*.tmp", backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v2 workspace manifest: %w", err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v3-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}

func workspaceV2BackupPath(projectDir string) string {
	base := filepath.Join(projectDir, ".dev0.v2")
	raw := fsutil.UniqueBackupPath(base)
	suffix := strings.TrimPrefix(raw, base+".bak-")
	cand := filepath.Join(projectDir, fmt.Sprintf(".dev0.v2.%s.bak.json", suffix))
	if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	for i := 1; i < 1000; i++ {
		alt := filepath.Join(projectDir, fmt.Sprintf(".dev0.v2.%s-%d.bak.json", suffix, i))
		if _, err := os.Stat(alt); errors.Is(err, os.ErrNotExist) {
			return alt
		}
	}
	return filepath.Join(projectDir, fmt.Sprintf(".dev0.v2.%s-%d.bak.json", suffix, time.Now().UnixNano()))
}
