package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// WorkspaceSchemaVersionV5 is the v6.0.0 schema version for .dev0.json manifests with overlays.
const WorkspaceSchemaVersionV5 = 5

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

// ToV4 projects WorkspaceManifestV5 onto WorkspaceManifestV4 for subsystems consuming v4 structs.
func (m WorkspaceManifestV5) ToV4() *WorkspaceManifestV4 {
	out := &WorkspaceManifestV4{
		SchemaVersion: WorkspaceSchemaVersionV4,
		Name:          m.Name,
		Domain:        m.Domain,
		Runtime:       m.Runtime,
		Editor:        m.Editor,
		ProxyPort:     m.ProxyPort,
		DocRoot:       m.DocRoot,
		Runtimes:      m.Runtimes,
		Services:      slices.Clone(m.Services),
		Watchers:      slices.Clone(m.Watchers),
		Tasks:         slices.Clone(m.Tasks),
		Routes:        slices.Clone(m.Routes),
		LogFiles:      slices.Clone(m.LogFiles),
	}
	if m.Database != nil {
		cp := *m.Database
		out.Database = &cp
	}
	if m.Env != nil {
		out.Env = make(map[string]string, len(m.Env))
		for k, v := range m.Env {
			out.Env[k] = v
		}
	}
	if m.Hooks != nil {
		out.Hooks = make(map[string]string, len(m.Hooks))
		for k, v := range m.Hooks {
			out.Hooks[k] = v
		}
	}
	if m.Remote != nil {
		cp := *m.Remote
		out.Remote = &cp
	}
	if m.Proxy != nil {
		cp := *m.Proxy
		out.Proxy = &cp
	}
	return out
}

// Validate checks WorkspaceManifestV5 base fields and all declared overlays.
func (m WorkspaceManifestV5) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV5 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV5)
	}
	if err := m.ToV4().Validate(); err != nil {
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

// AdaptWorkspaceManifestV4 converts a v4 WorkspaceManifestV4 into WorkspaceManifestV5 losslessly.
func AdaptWorkspaceManifestV4(v4 WorkspaceManifestV4) *WorkspaceManifestV5 {
	out := &WorkspaceManifestV5{
		SchemaVersion: WorkspaceSchemaVersionV5,
		Name:          v4.Name,
		Domain:        v4.Domain,
		Runtime:       v4.Runtime,
		Editor:        v4.Editor,
		ProxyPort:     v4.ProxyPort,
		DocRoot:       v4.DocRoot,
		Runtimes:      v4.Runtimes,
		Services:      slices.Clone(v4.Services),
		Watchers:      slices.Clone(v4.Watchers),
		Tasks:         slices.Clone(v4.Tasks),
		Routes:        slices.Clone(v4.Routes),
		LogFiles:      slices.Clone(v4.LogFiles),
	}
	if v4.Database != nil {
		cp := *v4.Database
		out.Database = &cp
	}
	if v4.Env != nil {
		out.Env = make(map[string]string, len(v4.Env))
		for k, v := range v4.Env {
			out.Env[k] = v
		}
	}
	if v4.Hooks != nil {
		out.Hooks = make(map[string]string, len(v4.Hooks))
		for k, v := range v4.Hooks {
			out.Hooks[k] = v
		}
	}
	if v4.Remote != nil {
		cp := *v4.Remote
		out.Remote = &cp
	}
	if v4.Proxy != nil {
		cp := *v4.Proxy
		out.Proxy = &cp
	}
	return out
}

// ParseWorkspaceManifestV5 decodes .dev0.json bytes into WorkspaceManifestV5, losslessly
// auto-adapting v2, v3, and v4 manifests (returning needsMigration=true).
// Manifests below v2, negative, or above v5 are rejected.
func ParseWorkspaceManifestV5(data []byte) (*WorkspaceManifestV5, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version < WorkspaceSchemaVersionV2 {
		return nil, false, errWorkspaceLegacyUnsupported(version)
	}
	if version > WorkspaceSchemaVersionV5 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV5)
	}
	if version == WorkspaceSchemaVersionV5 {
		var m WorkspaceManifestV5
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v5: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v5: %w", err)
		}
		return &m, false, nil
	}
	v4, _, err := ParseWorkspaceManifest(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV4(*v4)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v5: %w", err)
	}
	return adapted, true, nil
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
