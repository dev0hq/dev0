package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dev0hq/dev0/internal/fsutil"
)

// WorkspaceSchemaVersionV7 is the v8.0.0 schema version for .dev0.json manifests extending v6
// with declarative worktree stack templates (redisPrefix, preTeardown hooks, promptOnPrClose).
const WorkspaceSchemaVersionV7 = 7

const (
	maxWorktreeTemplateHooks = 16
	maxWorktreeHookCmdLen    = 512
)

var worktreeRedisPrefixPattern = regexp.MustCompile(`^[A-Za-z0-9_:{}.-]{1,64}$`)

// WorkspaceWorktreeTemplateV7 declares reusable defaults and trusted lifecycle hooks for
// ephemeral branch worktree stacks in .dev0.json schemaVersion 7.
// postCreate and preTeardown hooks execute ONLY when the workspace passes fail-closed SHA-256
// trust store verification.
type WorkspaceWorktreeTemplateV7 struct {
	BaseDir         string            `json:"baseDir,omitempty"`
	DomainSuffix    string            `json:"domainSuffix,omitempty"`
	CloneDB         bool              `json:"cloneDb,omitempty"`
	RedisPrefix     string            `json:"redisPrefix,omitempty"`
	EnvOverrides    map[string]string `json:"envOverrides,omitempty"`
	PostCreate      []string          `json:"postCreate,omitempty"`
	PreTeardown     []string          `json:"preTeardown,omitempty"`
	PromptOnPRClose bool              `json:"promptOnPrClose,omitempty"`
}

// Validate checks v7 worktree template fields for safe paths, safe redis prefix tokens,
// bounded hook commands, and zero embedded credentials.
func (w *WorkspaceWorktreeTemplateV7) Validate() error {
	if w == nil {
		return nil
	}
	base := WorkspaceWorktreeTemplate{
		BaseDir:      w.BaseDir,
		DomainSuffix: w.DomainSuffix,
		CloneDB:      w.CloneDB,
		EnvOverrides: w.EnvOverrides,
		PostCreate:   w.PostCreate,
	}
	if err := base.Validate(); err != nil {
		return err
	}
	if rp := strings.TrimSpace(w.RedisPrefix); rp != "" {
		if hasControlChars(rp) || !worktreeRedisPrefixPattern.MatchString(rp) {
			return fmt.Errorf("invalid workspace worktree redisPrefix %q", w.RedisPrefix)
		}
		// Reject glob characters that could widen Redis SCAN/DEL cleanup beyond the intended prefix.
		if strings.ContainsAny(rp, "*?[]\\") {
			return fmt.Errorf("workspace worktree redisPrefix %q must not contain glob characters", w.RedisPrefix)
		}
	}
	if err := validateWorktreeHookList("postCreate", w.PostCreate); err != nil {
		return err
	}
	if err := validateWorktreeHookList("preTeardown", w.PreTeardown); err != nil {
		return err
	}
	return nil
}

func validateWorktreeHookList(name string, hooks []string) error {
	if len(hooks) > maxWorktreeTemplateHooks {
		return fmt.Errorf("workspace worktree %s exceeds max %d commands", name, maxWorktreeTemplateHooks)
	}
	for i, cmd := range hooks {
		trimmed := strings.TrimSpace(cmd)
		if trimmed == "" || hasControlChars(cmd) {
			return fmt.Errorf("invalid workspace worktree %s command at index %d", name, i)
		}
		if len(trimmed) > maxWorktreeHookCmdLen {
			return fmt.Errorf("workspace worktree %s command at index %d exceeds %d bytes", name, i, maxWorktreeHookCmdLen)
		}
	}
	return nil
}

// WorkspaceManifestV7 is the declarative .dev0.json v7 workspace schema.
type WorkspaceManifestV7 struct {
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

// ToV6 projects WorkspaceManifestV7 onto WorkspaceManifestV6 for subsystems consuming v6 structs.
func (m WorkspaceManifestV7) ToV6() *WorkspaceManifestV6 {
	out := &WorkspaceManifestV6{
		SchemaVersion: WorkspaceSchemaVersionV6,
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
		wt := &WorkspaceWorktreeTemplate{
			BaseDir:      m.Worktree.BaseDir,
			DomainSuffix: m.Worktree.DomainSuffix,
			CloneDB:      m.Worktree.CloneDB,
			PostCreate:   slices.Clone(m.Worktree.PostCreate),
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

// Validate checks WorkspaceManifestV7 base fields, overlays, queriesDir, and v7 worktree template.
func (m WorkspaceManifestV7) Validate() error {
	if m.SchemaVersion != WorkspaceSchemaVersionV7 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV7)
	}
	if err := m.ToV6().Validate(); err != nil {
		return err
	}
	return m.Worktree.Validate()
}

// AdaptWorkspaceManifestV6 converts a WorkspaceManifestV6 into WorkspaceManifestV7 losslessly.
func AdaptWorkspaceManifestV6(v6 WorkspaceManifestV6) *WorkspaceManifestV7 {
	out := &WorkspaceManifestV7{
		SchemaVersion: WorkspaceSchemaVersionV7,
		Name:          v6.Name,
		Domain:        v6.Domain,
		Runtime:       v6.Runtime,
		Editor:        v6.Editor,
		ProxyPort:     v6.ProxyPort,
		DocRoot:       v6.DocRoot,
		Runtimes:      v6.Runtimes,
		Services:      slices.Clone(v6.Services),
		Watchers:      slices.Clone(v6.Watchers),
		Tasks:         slices.Clone(v6.Tasks),
		Routes:        slices.Clone(v6.Routes),
		LogFiles:      slices.Clone(v6.LogFiles),
		QueriesDir:    v6.QueriesDir,
	}
	if v6.Database != nil {
		cp := *v6.Database
		out.Database = &cp
	}
	if v6.Env != nil {
		out.Env = make(map[string]string, len(v6.Env))
		for k, v := range v6.Env {
			out.Env[k] = v
		}
	}
	if v6.Hooks != nil {
		out.Hooks = make(map[string]string, len(v6.Hooks))
		for k, v := range v6.Hooks {
			out.Hooks[k] = v
		}
	}
	if v6.Remote != nil {
		cp := *v6.Remote
		out.Remote = &cp
	}
	if v6.Proxy != nil {
		cp := *v6.Proxy
		out.Proxy = &cp
	}
	if v6.Overlays != nil {
		out.Overlays = make(map[string]WorkspaceOverlay, len(v6.Overlays))
		for k, v := range v6.Overlays {
			v.SSHTunnels = slices.Clone(v.SSHTunnels)
			out.Overlays[k] = v
		}
	}
	if v6.Worktree != nil {
		wt := &WorkspaceWorktreeTemplateV7{
			BaseDir:      v6.Worktree.BaseDir,
			DomainSuffix: v6.Worktree.DomainSuffix,
			CloneDB:      v6.Worktree.CloneDB,
			PostCreate:   slices.Clone(v6.Worktree.PostCreate),
		}
		if v6.Worktree.EnvOverrides != nil {
			wt.EnvOverrides = make(map[string]string, len(v6.Worktree.EnvOverrides))
			for k, v := range v6.Worktree.EnvOverrides {
				wt.EnvOverrides[k] = v
			}
		}
		out.Worktree = wt
	}
	return out
}

// ParseWorkspaceManifestV7 decodes .dev0.json bytes into WorkspaceManifestV7, losslessly
// auto-adapting v4, v5, and v6 manifests (returning needsMigration=true).
// Manifests below v4, negative, or above v7 are rejected.
func ParseWorkspaceManifestV7(data []byte) (*WorkspaceManifestV7, bool, error) {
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
	if version > WorkspaceSchemaVersionV7 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV7)
	}
	if version == WorkspaceSchemaVersionV7 {
		var m WorkspaceManifestV7
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, false, fmt.Errorf("parse workspace manifest v7: %w", err)
		}
		if err := m.Validate(); err != nil {
			return nil, false, fmt.Errorf("validate workspace manifest v7: %w", err)
		}
		return &m, false, nil
	}
	v6, _, err := ParseWorkspaceManifestV6(data)
	if err != nil {
		return nil, true, err
	}
	adapted := AdaptWorkspaceManifestV6(*v6)
	if err := adapted.Validate(); err != nil {
		return nil, true, fmt.Errorf("validate adapted workspace manifest v7: %w", err)
	}
	return adapted, true, nil
}

// LoadWorkspaceManifestV7 loads <projectDir>/.dev0.json as WorkspaceManifestV7,
// auto-adapting v4/v5/v6 manifests losslessly. Missing files return (nil, false, nil).
func LoadWorkspaceManifestV7(projectDir string) (*WorkspaceManifestV7, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV7(data)
}

// MigrateWorkspaceFileV7 upgrades a v4/v5/v6 <projectDir>/.dev0.json to canonical v7 JSON
// atomically, writing a 0600 timestamped legacy backup first. Already-v7 files are untouched.
func MigrateWorkspaceFileV7(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	manifest, needsMigration, err := ParseWorkspaceManifestV7(raw)
	if err != nil {
		return err
	}
	if !needsMigration {
		return nil
	}
	out, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal workspace manifest v7: %w", err)
	}
	out = append(out, '\n')

	backupPath := workspaceLegacyBackupPath(projectDir, version)
	if err := fsutil.WriteAtomicTemp(projectDir, fmt.Sprintf(".dev0-v%d-bak-*.tmp", version), backupPath, raw, 0o600); err != nil {
		return fmt.Errorf("backup v%d workspace manifest: %w", version, err)
	}
	target := filepath.Join(projectDir, WorkspaceManifestFilename)
	if err := fsutil.WriteAtomicTemp(projectDir, ".dev0-v7-*.tmp", target, out, 0o644); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("write migrated workspace manifest: %w", err)
	}
	return nil
}
