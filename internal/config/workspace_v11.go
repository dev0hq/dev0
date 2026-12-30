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

// WorkspaceSchemaVersionV11 is the v12.0.0 canonical schema version for .dev0.json manifests.
// Direct v7 adaptation is retired; v8, v9, and v10 manifests auto-adapt losslessly to v11.
const WorkspaceSchemaVersionV11 = 11

// WorkspaceManifestV11 is the declarative .dev0.json v11 workspace schema.
type WorkspaceManifestV11 struct {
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

func cloneWorktreeTemplateV7(src *WorkspaceWorktreeTemplateV7) *WorkspaceWorktreeTemplateV7 {
	if src == nil {
		return nil
	}
	wt := &WorkspaceWorktreeTemplateV7{
		BaseDir:         src.BaseDir,
		DomainSuffix:    src.DomainSuffix,
		CloneDB:         src.CloneDB,
		RedisPrefix:     src.RedisPrefix,
		PostCreate:      slices.Clone(src.PostCreate),
		PreTeardown:     slices.Clone(src.PreTeardown),
		PromptOnPRClose: src.PromptOnPRClose,
	}
	if src.EnvOverrides != nil {
		wt.EnvOverrides = make(map[string]string, len(src.EnvOverrides))
		for k, v := range src.EnvOverrides {
			wt.EnvOverrides[k] = v
		}
	}
	return wt
}

func cloneWorkspaceOverlays(src map[string]WorkspaceOverlay) map[string]WorkspaceOverlay {
	if src == nil {
		return nil
	}
	out := make(map[string]WorkspaceOverlay, len(src))
	for k, v := range src {
		v.SSHTunnels = slices.Clone(v.SSHTunnels)
		out[k] = v
	}
	return out
}

func cloneStringMap(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

// ToV10 projects WorkspaceManifestV11 onto WorkspaceManifestV10 losslessly.
func (m WorkspaceManifestV11) ToV10() *WorkspaceManifestV10 {
	out := &WorkspaceManifestV10{
		SchemaVersion: WorkspaceSchemaVersionV10,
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
		Env:           cloneStringMap(m.Env),
		Hooks:         cloneStringMap(m.Hooks),
		Overlays:      cloneWorkspaceOverlays(m.Overlays),
		ActiveOverlay: m.ActiveOverlay,
		QueriesDir:    m.QueriesDir,
		Worktree:      cloneWorktreeTemplateV7(m.Worktree),
	}
	if m.Database != nil {
		cp := *m.Database
		out.Database = &cp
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

// Validate checks WorkspaceManifestV11 fields, overlays, activeOverlay, queriesDir, and worktree template.
func (m WorkspaceManifestV11) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV11 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV11)
	}
	return m.ToV10().Validate()
}

// AdaptWorkspaceManifestV10 converts a WorkspaceManifestV10 into WorkspaceManifestV11 losslessly.
func AdaptWorkspaceManifestV10(v10 WorkspaceManifestV10) *WorkspaceManifestV11 {
	out := &WorkspaceManifestV11{
		SchemaVersion: WorkspaceSchemaVersionV11,
		Name:          v10.Name,
		Domain:        v10.Domain,
		Runtime:       v10.Runtime,
		Editor:        v10.Editor,
		ProxyPort:     v10.ProxyPort,
		DocRoot:       v10.DocRoot,
		Runtimes:      v10.Runtimes,
		Services:      slices.Clone(v10.Services),
		Watchers:      slices.Clone(v10.Watchers),
		Tasks:         slices.Clone(v10.Tasks),
		Routes:        slices.Clone(v10.Routes),
		LogFiles:      slices.Clone(v10.LogFiles),
		Env:           cloneStringMap(v10.Env),
		Hooks:         cloneStringMap(v10.Hooks),
		Overlays:      cloneWorkspaceOverlays(v10.Overlays),
		ActiveOverlay: v10.ActiveOverlay,
		QueriesDir:    v10.QueriesDir,
		Worktree:      cloneWorktreeTemplateV7(v10.Worktree),
	}
	if v10.Database != nil {
		cp := *v10.Database
		out.Database = &cp
	}
	if v10.Remote != nil {
		cp := *v10.Remote
		out.Remote = &cp
	}
	if v10.Proxy != nil {
		cp := *v10.Proxy
		out.Proxy = &cp
	}
	return out
}

// ParseWorkspaceManifestV11 decodes .dev0.json bytes into WorkspaceManifestV11, losslessly
// auto-adapting v8, v9, and v10 manifests (returning needsMigration=true).
// Manifests below v8, negative, or above v11 are rejected with an upgrade-via-v11.x hint.
func ParseWorkspaceManifestV11(data []byte) (*WorkspaceManifestV11, bool, error) {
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
		var m WorkspaceManifestV11
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v11: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v11: %w", err)
		}
		return &m, false, nil
	}
	v10, _, err := ParseWorkspaceManifestV10(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV10(*v10)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v11: %w", err)
	}
	return adapted, true, nil
}

// LoadWorkspaceManifestV11 loads <projectDir>/.dev0.json as WorkspaceManifestV11,
// auto-adapting v8/v9/v10 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV11(projectDir string) (*WorkspaceManifestV11, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV11(data)
}

// MigrateWorkspaceFileV11 upgrades a v8/v9/v10 <projectDir>/.dev0.json to canonical v11 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v11 files are untouched.
func MigrateWorkspaceFileV11(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV11(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v11: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v11-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
