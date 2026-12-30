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

// WorkspaceSchemaVersionV9 is the v10.0.0 canonical schema version for .dev0.json manifests.
// Direct v5 adaptation is retired; v6, v7, and v8 manifests auto-adapt losslessly to v9.
const WorkspaceSchemaVersionV9 = 9

// WorkspaceManifestV9 is the declarative .dev0.json v9 workspace schema adding per-workspace activeOverlay.
type WorkspaceManifestV9 struct {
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

// ToV8 projects WorkspaceManifestV9 onto WorkspaceManifestV8 (dropping activeOverlay).
func (m WorkspaceManifestV9) ToV8() *WorkspaceManifestV8 {
	out := &WorkspaceManifestV8{
		SchemaVersion: WorkspaceSchemaVersionV8,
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

// Validate checks WorkspaceManifestV9 fields, overlays, activeOverlay, queriesDir, and worktree template.
func (m WorkspaceManifestV9) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV9 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV9)
	}
	if err := m.ToV8().Validate(); err != nil {
		return err
	}
	if ov := strings.TrimSpace(m.ActiveOverlay); ov != "" {
		if hasControlChars(m.ActiveOverlay) || !overlayNamePattern.MatchString(ov) {
			return fmt.Errorf("invalid workspace activeOverlay %q", m.ActiveOverlay)
		}
	}
	return nil
}

// AdaptWorkspaceManifestV8 converts a WorkspaceManifestV8 into WorkspaceManifestV9 losslessly.
func AdaptWorkspaceManifestV8(v8 WorkspaceManifestV8) *WorkspaceManifestV9 {
	out := &WorkspaceManifestV9{
		SchemaVersion: WorkspaceSchemaVersionV9,
		Name:          v8.Name,
		Domain:        v8.Domain,
		Runtime:       v8.Runtime,
		Editor:        v8.Editor,
		ProxyPort:     v8.ProxyPort,
		DocRoot:       v8.DocRoot,
		Runtimes:      v8.Runtimes,
		Services:      slices.Clone(v8.Services),
		Watchers:      slices.Clone(v8.Watchers),
		Tasks:         slices.Clone(v8.Tasks),
		Routes:        slices.Clone(v8.Routes),
		LogFiles:      slices.Clone(v8.LogFiles),
		QueriesDir:    v8.QueriesDir,
	}
	if v8.Database != nil {
		cp := *v8.Database
		out.Database = &cp
	}
	if v8.Env != nil {
		out.Env = make(map[string]string, len(v8.Env))
		for k, v := range v8.Env {
			out.Env[k] = v
		}
	}
	if v8.Hooks != nil {
		out.Hooks = make(map[string]string, len(v8.Hooks))
		for k, v := range v8.Hooks {
			out.Hooks[k] = v
		}
	}
	if v8.Remote != nil {
		cp := *v8.Remote
		out.Remote = &cp
	}
	if v8.Proxy != nil {
		cp := *v8.Proxy
		out.Proxy = &cp
	}
	if v8.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(v8.Overlays))
		for k, v := range v8.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	if v8.Worktree != nil {
		wt := &WorkspaceWorktreeTemplateV7{
			BaseDir:         v8.Worktree.BaseDir,
			DomainSuffix:    v8.Worktree.DomainSuffix,
			CloneDB:         v8.Worktree.CloneDB,
			RedisPrefix:     v8.Worktree.RedisPrefix,
			PostCreate:      slices.Clone(v8.Worktree.PostCreate),
			PreTeardown:     slices.Clone(v8.Worktree.PreTeardown),
			PromptOnPRClose: v8.Worktree.PromptOnPRClose,
		}
		if v8.Worktree.EnvOverrides != nil {
			wt.EnvOverrides = make(map[string]string, len(v8.Worktree.EnvOverrides))
			for k, v := range v8.Worktree.EnvOverrides {
				wt.EnvOverrides[k] = v
			}
		}
		out.Worktree = wt
	}
	return out
}

// ParseWorkspaceManifestV9 decodes .dev0.json bytes into WorkspaceManifestV9, losslessly
// auto-adapting v6, v7, and v8 manifests (returning needsMigration=true).
// Manifests below v6, negative, or above v9 are rejected with an upgrade-via-v9.x hint.
func ParseWorkspaceManifestV9(data []byte) (*WorkspaceManifestV9, bool, error) {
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
	if version > WorkspaceSchemaVersionV9 {
		v11, _, err := ParseWorkspaceManifestV11(data)
		if err != nil {
			return nil, false, err
		}
		return v11.ToV10().ToV9(), false, nil
	}
	if version == WorkspaceSchemaVersionV9 {
		var m WorkspaceManifestV9
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v9: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v9: %w", err)
		}
		return &m, false, nil
	}
	v8, _, err := ParseWorkspaceManifestV8(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV8(*v8)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v9: %w", err)
	}
	return adapted, true, nil
}

// LoadWorkspaceManifestV9 loads <projectDir>/.dev0.json as WorkspaceManifestV9,
// auto-adapting v6/v7/v8 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV9(projectDir string) (*WorkspaceManifestV9, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV9(data)
}

// MigrateWorkspaceFileV9 upgrades a v6/v7/v8 <projectDir>/.dev0.json to canonical v9 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v9 files are untouched.
func MigrateWorkspaceFileV9(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV9(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v9: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v9-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
