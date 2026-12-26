package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// WorkspaceOverlay defines a declarative per-environment overlay inside .dev0.json v5.
// Overlays contain only non-secret identifiers and references; credentials stay in the OS keyring.
type WorkspaceOverlay struct {
	Env        string   `json:"env,omitempty"`
	DBConnID   string   `json:"dbConnId,omitempty"`
	HTTPEnv    string   `json:"httpEnv,omitempty"`
	SSHTunnels []string `json:"sshTunnels,omitempty"`
	SafeMode   bool     `json:"safeMode,omitempty"`
}

// Validate checks overlay fields for safety and rejects control characters or secret-like inline URIs.
func (o WorkspaceOverlay) Validate() error {
	for label, val := range map[string]string{
		"env":      o.Env,
		"dbConnId": o.DBConnID,
		"httpEnv":  o.HTTPEnv,
	} {
		trimmed := strings.TrimSpace(val)
		if hasControlChars(trimmed) {
			return fmt.Errorf("overlay %s contains control characters", label)
		}
		if strings.Contains(trimmed, "://") && strings.Contains(trimmed, "@") {
			return fmt.Errorf("overlay %s must not embed credentials", label)
		}
	}
	for _, t := range o.SSHTunnels {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" || hasControlChars(trimmed) {
			return fmt.Errorf("overlay contains invalid sshTunnel entry %q", t)
		}
	}
	return nil
}

// IsProdOverlay returns true when the overlay name or env indicates a production target.
func IsProdOverlay(name string, ov WorkspaceOverlay) bool {
	isProdToken := func(s string) bool {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "prod", "production", "live":
			return true
		}
		return false
	}
	return isProdToken(name) || isProdToken(ov.Env)
}

// WorkspaceManifestV5 is the declarative .dev0.json v5 workspace schema extending v4 with overlays.
type WorkspaceManifestV5 struct {
	SchemaVersion int                         `json:"schemaVersion"`
	Name          string                      `json:"name,omitempty"`
	Domain        string                      `json:"domain,omitempty"`
	Runtime       string                      `json:"runtime,omitempty"`
	Editor        string                      `json:"editor,omitempty"`
	ProxyPort     int                         `json:"proxyPort,omitempty"`
	DocRoot       string                      `json:"docRoot,omitempty"`
	Runtimes      WorkspaceRuntimes           `json:"runtimes,omitempty"`
	Services      []string                    `json:"services,omitempty"`
	Watchers      []WatcherSpec               `json:"watchers,omitempty"`
	Tasks         []WorkspaceTask             `json:"tasks,omitempty"`
	Database      *WorkspaceDatabase          `json:"database,omitempty"`
	Env           map[string]string           `json:"env,omitempty"`
	Routes        []WorkspaceRoute            `json:"routes,omitempty"`
	Hooks         map[string]string           `json:"hooks,omitempty"`
	LogFiles      []string                    `json:"logFiles,omitempty"`
	Remote        *WorkspaceRemote            `json:"remote,omitempty"`
	Proxy         *WorkspaceProxy             `json:"proxy,omitempty"`
	Overlays      map[string]WorkspaceOverlay `json:"overlays,omitempty"`
}

// Validate checks WorkspaceManifestV5 base fields and all declared overlays.
func (m WorkspaceManifestV5) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV5 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV5)
	}
	if err := validateWorkspaceBase(workspaceBaseFields{
		Name:      m.Name,
		Domain:    m.Domain,
		Runtime:   m.Runtime,
		Editor:    m.Editor,
		ProxyPort: m.ProxyPort,
		DocRoot:   m.DocRoot,
		Runtimes:  m.Runtimes,
		Services:  m.Services,
		Watchers:  m.Watchers,
		Tasks:     m.Tasks,
		Database:  m.Database,
		Env:       m.Env,
		Routes:    m.Routes,
		Hooks:     m.Hooks,
		LogFiles:  m.LogFiles,
		Remote:    m.Remote,
		Proxy:     m.Proxy,
	}); err != nil {
		return err
	}
	for name, ov := range m.Overlays {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || !overlayNamePattern.MatchString(trimmed) || hasControlChars(name) {
			return fmt.Errorf("invalid workspace overlay name %q", name)
		}
		if err := ov.Validate(); err != nil {
			return fmt.Errorf("workspace overlay %q: %w", name, err)
		}
	}
	return nil
}

// ParseWorkspaceManifestV5 decodes .dev0.json bytes into WorkspaceManifestV5.
// Manifests below v5, negative, or above v5 are rejected.
func ParseWorkspaceManifestV5(data []byte) (*WorkspaceManifestV5, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version < WorkspaceSchemaVersionV5 {
		return nil, false, errWorkspaceLegacyUnsupported(version)
	}
	if version > WorkspaceSchemaVersionV5 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV5)
	}
	var m WorkspaceManifestV5
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, false, fmt.Errorf("parse workspace manifest v5: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, false, fmt.Errorf("validate workspace manifest v5: %w", err)
	}
	return &m, false, nil
}

// LoadWorkspaceManifestV5 loads <projectDir>/.dev0.json as WorkspaceManifestV5,
// auto-adapting v2/v3/v4 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV5(projectDir string) (*WorkspaceManifestV5, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV5(data)
}

// MigrateWorkspaceFileV5 upgrades a v2/v3/v4 <projectDir>/.dev0.json to canonical v5 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v5 files are untouched.
func MigrateWorkspaceFileV5(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV5(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v5: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v5-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
