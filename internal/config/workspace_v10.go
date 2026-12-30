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

// WorkspaceSchemaVersionV10 is the v11.0.0 canonical schema version for .dev0.json manifests.
// Direct v6 adaptation is retired; v7, v8, and v9 manifests auto-adapt losslessly to v10.
const WorkspaceSchemaVersionV10 = 10

// WorkspaceManifestV10 is the declarative .dev0.json v10 workspace schema.
type WorkspaceManifestV10 struct {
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
	ActiveOverlay string                       `json:"activeOverlay,omitempty"`
	QueriesDir    string                       `json:"queriesDir,omitempty"`
	Worktree      *WorkspaceWorktreeTemplateV7 `json:"worktree,omitempty"`
}

// ToV9 projects WorkspaceManifestV10 onto WorkspaceManifestV9 losslessly.
func (m WorkspaceManifestV10) ToV9() *WorkspaceManifestV9 {
	out := &WorkspaceManifestV9{
		SchemaVersion: WorkspaceSchemaVersionV9,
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
		ActiveOverlay: m.ActiveOverlay,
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

// Validate checks WorkspaceManifestV10 fields, overlays, activeOverlay, queriesDir, and worktree template.
func (m WorkspaceManifestV10) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV10 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV10)
	}
	return m.ToV9().Validate()
}

// AdaptWorkspaceManifestV9 converts a WorkspaceManifestV9 into WorkspaceManifestV10 losslessly.
func AdaptWorkspaceManifestV9(v9 WorkspaceManifestV9) *WorkspaceManifestV10 {
	out := &WorkspaceManifestV10{
		SchemaVersion: WorkspaceSchemaVersionV10,
		Name:          v9.Name,
		Domain:        v9.Domain,
		Runtime:       v9.Runtime,
		Editor:        v9.Editor,
		ProxyPort:     v9.ProxyPort,
		DocRoot:       v9.DocRoot,
		Runtimes:      v9.Runtimes,
		Services:      slices.Clone(v9.Services),
		Watchers:      slices.Clone(v9.Watchers),
		Tasks:         slices.Clone(v9.Tasks),
		Routes:        slices.Clone(v9.Routes),
		LogFiles:      slices.Clone(v9.LogFiles),
		ActiveOverlay: v9.ActiveOverlay,
		QueriesDir:    v9.QueriesDir,
	}
	if v9.Database != nil {
		cp := *v9.Database
		out.Database = &cp
	}
	if v9.Env != nil {
		out.Env = make(map[string]string, len(v9.Env))
		for k, v := range v9.Env {
			out.Env[k] = v
		}
	}
	if v9.Hooks != nil {
		out.Hooks = make(map[string]string, len(v9.Hooks))
		for k, v := range v9.Hooks {
			out.Hooks[k] = v
		}
	}
	if v9.Remote != nil {
		cp := *v9.Remote
		out.Remote = &cp
	}
	if v9.Proxy != nil {
		cp := *v9.Proxy
		out.Proxy = &cp
	}
	if v9.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(v9.Overlays))
		for k, v := range v9.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	if v9.Worktree != nil {
		wt := &WorkspaceWorktreeTemplateV7{
			BaseDir:         v9.Worktree.BaseDir,
			DomainSuffix:    v9.Worktree.DomainSuffix,
			CloneDB:         v9.Worktree.CloneDB,
			RedisPrefix:     v9.Worktree.RedisPrefix,
			PostCreate:      slices.Clone(v9.Worktree.PostCreate),
			PreTeardown:     slices.Clone(v9.Worktree.PreTeardown),
			PromptOnPRClose: v9.Worktree.PromptOnPRClose,
		}
		if v9.Worktree.EnvOverrides != nil {
			wt.EnvOverrides = make(map[string]string, len(v9.Worktree.EnvOverrides))
			for k, v := range v9.Worktree.EnvOverrides {
				wt.EnvOverrides[k] = v
			}
		}
		out.Worktree = wt
	}
	return out
}

// ParseWorkspaceManifestV10 decodes .dev0.json bytes into WorkspaceManifestV10, losslessly
// auto-adapting v7, v8, and v9 manifests (returning needsMigration=true).
// Manifests below v7, negative, or above v10 are rejected with an upgrade-via-v10.x hint.
func ParseWorkspaceManifestV10(data []byte) (*WorkspaceManifestV10, bool, error) {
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
	if version > WorkspaceSchemaVersionV11 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV11)
	}
	if version == WorkspaceSchemaVersionV11 {
		v11, _, err := ParseWorkspaceManifestV11(data)
		if err != nil {
			return nil, false, err
		}
		return v11.ToV10(), false, nil
	}
	if version == WorkspaceSchemaVersionV10 {
		var m WorkspaceManifestV10
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v10: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v10: %w", err)
		}
		return &m, false, nil
	}
	v9, _, err := ParseWorkspaceManifestV9(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV9(*v9)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v10: %w", err)
	}
	return adapted, true, nil
}

// LoadWorkspaceManifestV10 loads <projectDir>/.dev0.json as WorkspaceManifestV10,
// auto-adapting v7/v8/v9 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV10(projectDir string) (*WorkspaceManifestV10, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV10(data)
}

// MigrateWorkspaceFileV10 upgrades a v7/v8/v9 <projectDir>/.dev0.json to canonical v10 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v10 files are untouched.
func MigrateWorkspaceFileV10(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV10(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v10: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v10-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
