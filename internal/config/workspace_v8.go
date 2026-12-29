package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// WorkspaceSchemaVersionV8 is the v9.0.0 canonical schema version for .dev0.json manifests.
// Direct v4 adaptation is retired; v5, v6, and v7 manifests auto-adapt losslessly to v8.
const WorkspaceSchemaVersionV8 = 8

// WorkspaceManifestV8 is the declarative .dev0.json v8 workspace schema.
type WorkspaceManifestV8 struct {
	SchemaVersion int                          `json:"schemaVersion"`
	Name          string                       `json:"name,omitempty"`
	Domain        string                       `json:"domain,omitempty"`
	Runtime       string                       `json:"runtime,omitempty"`
	Editor        string                       `json:"editor,omitempty"`
	ProxyPort     int                          `json:"proxyPort,omitempty"`
	DocRoot       string                       `json:"docRoot,omitempty"`
	Runtimes      WorkspaceRuntimes            `json:"runtimes,omitempty"`
	Services      []string                     `json:"services,omitempty"`
	Watchers      []WatcherSpec                `json:"watchers,omitempty"`
	Tasks         []WorkspaceTask              `json:"tasks,omitempty"`
	Database      *WorkspaceDatabase           `json:"database,omitempty"`
	Env           map[string]string            `json:"env,omitempty"`
	Routes        []WorkspaceRoute             `json:"routes,omitempty"`
	Hooks         map[string]string            `json:"hooks,omitempty"`
	LogFiles      []string                     `json:"logFiles,omitempty"`
	Remote        *WorkspaceRemote             `json:"remote,omitempty"`
	Proxy         *WorkspaceProxy              `json:"proxy,omitempty"`
	Overlays      map[string]WorkspaceOverlay  `json:"overlays,omitempty"`
	QueriesDir    string                       `json:"queriesDir,omitempty"`
	Worktree      *WorkspaceWorktreeTemplateV7 `json:"worktree,omitempty"`
}

// ToV7 projects WorkspaceManifestV8 onto WorkspaceManifestV7.
func (m WorkspaceManifestV8) ToV7() *WorkspaceManifestV7 {
	out := &WorkspaceManifestV7{
		SchemaVersion: WorkspaceSchemaVersionV7,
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
		QueriesDir:    m.QueriesDir,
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
	if m.Worktree != nil {
		wt := &WorkspaceWorktreeTemplateV7{
			BaseDir:         m.Worktree.BaseDir,
			DomainSuffix:    m.Worktree.DomainSuffix,
			CloneDB:         m.Worktree.CloneDB,
			RedisPrefix:     m.Worktree.RedisPrefix,
			PostCreate:      slices.Clone(m.Worktree.PostCreate),
			PreTeardown:     slices.Clone(m.Worktree.PreTeardown),
			PromptOnPRClose: m.Worktree.PromptOnPRClose,
		}
		if m.Worktree.EnvOverrides != nil {
			wt.EnvOverrides = make(map[string]string, len(m.Worktree.EnvOverrides))
			for k, v := range m.Worktree.EnvOverrides {
				wt.EnvOverrides[k] = v
			}
		}
		out.Worktree = wt
	}
	return out
}

// Validate checks WorkspaceManifestV8 fields, overlays, queriesDir, and worktree template.
func (m WorkspaceManifestV8) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV8 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV8)
	}
	return m.ToV7().Validate()
}

// AdaptWorkspaceManifestV7 converts a WorkspaceManifestV7 into WorkspaceManifestV8 losslessly.
func AdaptWorkspaceManifestV7(v7 WorkspaceManifestV7) *WorkspaceManifestV8 {
	out := &WorkspaceManifestV8{
		SchemaVersion: WorkspaceSchemaVersionV8,
		Name:          v7.Name,
		Domain:        v7.Domain,
		Runtime:       v7.Runtime,
		Editor:        v7.Editor,
		ProxyPort:     v7.ProxyPort,
		DocRoot:       v7.DocRoot,
		Runtimes:      v7.Runtimes,
		Services:      slices.Clone(v7.Services),
		Watchers:      slices.Clone(v7.Watchers),
		Tasks:         slices.Clone(v7.Tasks),
		Routes:        slices.Clone(v7.Routes),
		LogFiles:      slices.Clone(v7.LogFiles),
		QueriesDir:    v7.QueriesDir,
	}
	if v7.Database != nil {
		cp := *v7.Database
		out.Database = &cp
	}
	if v7.Env != nil {
		out.Env = make(map[string]string, len(v7.Env))
		for k, v := range v7.Env {
			out.Env[k] = v
		}
	}
	if v7.Hooks != nil {
		out.Hooks = make(map[string]string, len(v7.Hooks))
		for k, v := range v7.Hooks {
			out.Hooks[k] = v
		}
	}
	if v7.Remote != nil {
		cp := *v7.Remote
		out.Remote = &cp
	}
	if v7.Proxy != nil {
		cp := *v7.Proxy
		out.Proxy = &cp
	}
	if v7.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(v7.Overlays))
		for k, v := range v7.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	if v7.Worktree != nil {
		wt := &WorkspaceWorktreeTemplateV7{
			BaseDir:         v7.Worktree.BaseDir,
			DomainSuffix:    v7.Worktree.DomainSuffix,
			CloneDB:         v7.Worktree.CloneDB,
			RedisPrefix:     v7.Worktree.RedisPrefix,
			PostCreate:      slices.Clone(v7.Worktree.PostCreate),
			PreTeardown:     slices.Clone(v7.Worktree.PreTeardown),
			PromptOnPRClose: v7.Worktree.PromptOnPRClose,
		}
		if v7.Worktree.EnvOverrides != nil {
			wt.EnvOverrides = make(map[string]string, len(v7.Worktree.EnvOverrides))
			for k, v := range v7.Worktree.EnvOverrides {
				wt.EnvOverrides[k] = v
			}
		}
		out.Worktree = wt
	}
	return out
}

// ParseWorkspaceManifestV8 decodes .dev0.json bytes into WorkspaceManifestV8, losslessly
// auto-adapting v6 and v7 manifests (returning needsMigration=true) and projecting v9 manifests
// onto WorkspaceManifestV8 for compatibility with callers not yet migrated to WorkspaceManifestV9.
// Manifests below v6, negative, or above v9 are rejected (v5 direct adaptation retired in v10.0.0).
func ParseWorkspaceManifestV8(data []byte) (*WorkspaceManifestV8, bool, error) {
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
	if version > WorkspaceSchemaVersionV9 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV9)
	}
	if version == WorkspaceSchemaVersionV9 {
		v9, _, err := ParseWorkspaceManifestV9(data)
		if err != nil {
			return nil, false, err
		}
		return v9.ToV8(), false, nil
	}
	if version == WorkspaceSchemaVersionV8 {
		var m WorkspaceManifestV8
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v8: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v8: %w", err)
		}
		return &m, false, nil
	}
	v7, _, err := ParseWorkspaceManifestV7(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV7(*v7)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v8: %w", err)
	}
	return adapted, true, nil
}

// LoadWorkspaceManifestV8 loads <projectDir>/.dev0.json as WorkspaceManifestV8,
// auto-adapting v5/v6/v7 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV8(projectDir string) (*WorkspaceManifestV8, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV8(data)
}

// ParseWorkspaceManifest delegates to ParseWorkspaceManifestV8.
func ParseWorkspaceManifest(data []byte) (*WorkspaceManifestV8, bool, error) {
	return ParseWorkspaceManifestV8(data)
}

// LoadWorkspaceManifest delegates to LoadWorkspaceManifestV8.
func LoadWorkspaceManifest(projectDir string) (*WorkspaceManifestV8, bool, error) {
	return LoadWorkspaceManifestV8(projectDir)
}

// MigrateWorkspaceFile delegates to MigrateWorkspaceFileV9.
func MigrateWorkspaceFile(projectDir string) error {
	return MigrateWorkspaceFileV9(projectDir)
}

// MigrateWorkspaceFileV8 upgrades a v5/v6/v7 <projectDir>/.dev0.json to canonical v8 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v8 files are untouched.
func MigrateWorkspaceFileV8(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV8(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v8: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v8-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
