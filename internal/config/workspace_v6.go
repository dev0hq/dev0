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

// WorkspaceSchemaVersionV6 is the v7.0.0 schema version for .dev0.json manifests extending v5
// with queriesDir and ephemeral worktree stack templates.
const WorkspaceSchemaVersionV6 = 6

// WorkspaceWorktreeTemplate declares reusable defaults for ephemeral branch worktree stacks.
type WorkspaceWorktreeTemplate struct {
	BaseDir      string            `json:"baseDir,omitempty"`
	DomainSuffix string            `json:"domainSuffix,omitempty"`
	CloneDB      bool              `json:"cloneDb,omitempty"`
	EnvOverrides map[string]string `json:"envOverrides,omitempty"`
	PostCreate   []string          `json:"postCreate,omitempty"`
}

// Validate checks worktree template fields for safe paths, clean env keys, and zero embedded credentials.
func (w *WorkspaceWorktreeTemplate) Validate() error {
	if w == nil {
		return nil
	}
	if err := validateRelativeWorkspacePath("worktree baseDir", w.BaseDir); err != nil {
		return err
	}
	suffix := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(w.DomainSuffix)), ".")
	if suffix != "" {
		if hasControlChars(suffix) || strings.Contains(suffix, "..") || !worktreeSuffixPattern.MatchString(suffix) {
			return fmt.Errorf("invalid workspace worktree domainSuffix %q", w.DomainSuffix)
		}
	}
	if err := validateWorkspaceEnv(w.EnvOverrides); err != nil {
		return err
	}
	for k, v := range w.EnvOverrides {
		if inlineURICredPattern.MatchString(v) || bearerPattern.MatchString(v) || pemKeyPattern.MatchString(v) {
			return fmt.Errorf("workspace worktree envOverride %q must not embed credentials", k)
		}
	}
	for i, cmd := range w.PostCreate {
		if strings.TrimSpace(cmd) == "" || hasControlChars(cmd) {
			return fmt.Errorf("invalid workspace worktree postCreate command at index %d", i)
		}
	}
	return nil
}

// WorkspaceManifestV6 is the declarative .dev0.json v6 workspace schema.
type WorkspaceManifestV6 struct {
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
	QueriesDir    string                      `json:"queriesDir,omitempty"`
	Worktree      *WorkspaceWorktreeTemplate  `json:"worktree,omitempty"`
}

// ToV5 projects WorkspaceManifestV6 onto WorkspaceManifestV5 for subsystems consuming v5 structs.
func (m WorkspaceManifestV6) ToV5() *WorkspaceManifestV5 {
	out := &WorkspaceManifestV5{
		SchemaVersion: WorkspaceSchemaVersionV5,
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
	if m.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(m.Overlays))
		for k, v := range m.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	return out
}

// Validate checks WorkspaceManifestV6 base fields, overlays, queriesDir, and worktree template.
func (m WorkspaceManifestV6) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV6 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV6)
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
	if err := validateWorkspaceOverlays(m.Overlays); err != nil {
		return err
	}
	if err := validateRelativeWorkspacePath("queriesDir", m.QueriesDir); err != nil {
		return err
	}
	if err := m.Worktree.Validate(); err != nil {
		return err
	}
	return nil
}

// AdaptWorkspaceManifestV5 converts a WorkspaceManifestV5 into WorkspaceManifestV6 losslessly.
func AdaptWorkspaceManifestV5(v5 WorkspaceManifestV5) *WorkspaceManifestV6 {
	out := &WorkspaceManifestV6{
		SchemaVersion: WorkspaceSchemaVersionV6,
		Name:          v5.Name,
		Domain:        v5.Domain,
		Runtime:       v5.Runtime,
		Editor:        v5.Editor,
		ProxyPort:     v5.ProxyPort,
		DocRoot:       v5.DocRoot,
		Runtimes:      v5.Runtimes,
		Services:      slices.Clone(v5.Services),
		Watchers:      slices.Clone(v5.Watchers),
		Tasks:         slices.Clone(v5.Tasks),
		Routes:        slices.Clone(v5.Routes),
		LogFiles:      slices.Clone(v5.LogFiles),
	}
	if v5.Database != nil {
		cp := *v5.Database
		out.Database = &cp
	}
	if v5.Env != nil {
		out.Env = make(map[string]string, len(v5.Env))
		for k, v := range v5.Env {
			out.Env[k] = v
		}
	}
	if v5.Hooks != nil {
		out.Hooks = make(map[string]string, len(v5.Hooks))
		for k, v := range v5.Hooks {
			out.Hooks[k] = v
		}
	}
	if v5.Remote != nil {
		cp := *v5.Remote
		out.Remote = &cp
	}
	if v5.Proxy != nil {
		cp := *v5.Proxy
		out.Proxy = &cp
	}
	if v5.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(v5.Overlays))
		for k, v := range v5.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	return out
}

// ParseWorkspaceManifestV6 decodes .dev0.json bytes into WorkspaceManifestV6.
// Manifests below v6, negative, or above v6 are rejected (v5 direct adaptation retired in v10.0.0).
func ParseWorkspaceManifestV6(data []byte) (*WorkspaceManifestV6, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version < WorkspaceSchemaVersionMin {
		return nil, false, errWorkspaceLegacyUnsupported(version)
	}
	if version > WorkspaceSchemaVersionV6 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV6)
	}
	var m WorkspaceManifestV6
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, false, fmt.Errorf("parse workspace manifest v6: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, false, fmt.Errorf("validate workspace manifest v6: %w", err)
	}
	return &m, false, nil
}

// LoadWorkspaceManifestV6 loads <projectDir>/.dev0.json as WorkspaceManifestV6,
// auto-adapting v3/v4/v5 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV6(projectDir string) (*WorkspaceManifestV6, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV6(data)
}

// MigrateWorkspaceFileV6 upgrades a v3/v4/v5 <projectDir>/.dev0.json to canonical v6 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v6 files are untouched.
func MigrateWorkspaceFileV6(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV6(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v6: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v6-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
