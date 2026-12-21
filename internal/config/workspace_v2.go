package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	// WorkspaceSchemaVersionV2 is the current schema version for declarative .dev0.json manifests.
	WorkspaceSchemaVersionV2 = 2
	// WorkspaceManifestFilename is the per-project manifest filename checked into repositories.
	WorkspaceManifestFilename = ".dev0.json"
	maxWorkspaceManifestBytes = 512 << 10 // 512 KiB
)

// WorkspaceRuntimesV2 declares desired local runtime versions for a workspace.
type WorkspaceRuntimesV2 struct {
	PHP      string `json:"php,omitempty"`
	Node     string `json:"node,omitempty"`
	Composer string `json:"composer,omitempty"`
}

// WorkspaceDatabaseV2 declares a workspace database configuration.
type WorkspaceDatabaseV2 struct {
	Engine      string `json:"engine,omitempty"`
	Name        string `json:"name,omitempty"`
	SeedCommand string `json:"seedCommand,omitempty"`
}

// WorkspaceTaskV2 defines a named project task command inside .dev0.json v2.
type WorkspaceTaskV2 struct {
	Name        string `json:"name"`
	Command     string `json:"command"`
	WorkDir     string `json:"workDir,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceRouteV2 defines a local reverse-proxy route rule inside .dev0.json v2.
type WorkspaceRouteV2 struct {
	Path        string `json:"path"`
	Target      string `json:"target,omitempty"`
	ProxyPass   string `json:"proxyPass,omitempty"`
	Description string `json:"description,omitempty"`
}

// WorkspaceManifestV2 is the declarative .dev0.json v2 workspace schema.
type WorkspaceManifestV2 struct {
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
}

// AdaptProjectManifestV1 converts a legacy v1 ProjectManifest into WorkspaceManifestV2.
func AdaptProjectManifestV1(v1 ProjectManifest) *WorkspaceManifestV2 {
	out := &WorkspaceManifestV2{
		SchemaVersion: WorkspaceSchemaVersionV2,
		Name:          v1.Name,
		Domain:        v1.Domain,
		Runtime:       v1.Runtime,
		Editor:        v1.Editor,
		ProxyPort:     v1.ProxyPort,
		DocRoot:       v1.DocRoot,
		Runtimes: WorkspaceRuntimesV2{
			PHP: v1.PHPVersion,
		},
	}
	if v1.Services != nil {
		out.Services = append([]string(nil), v1.Services...)
	}
	if v1.Watchers != nil {
		out.Watchers = append([]WatcherSpec(nil), v1.Watchers...)
	}
	if v1.LogFiles != nil {
		out.LogFiles = append([]string(nil), v1.LogFiles...)
	}
	if v1.Env != nil {
		out.Env = make(map[string]string, len(v1.Env))
		for k, v := range v1.Env {
			out.Env[k] = v
		}
	}
	if v1.Hooks != nil {
		out.Hooks = make(map[string]string, len(v1.Hooks))
		for k, v := range v1.Hooks {
			out.Hooks[k] = v
		}
	}
	return out
}

// Validate checks WorkspaceManifestV2 fields for schema compliance and path/env safety.
func (m WorkspaceManifestV2) Validate() error {
	if m.SchemaVersion < 1 || m.SchemaVersion > WorkspaceSchemaVersionV2 {
		return fmt.Errorf("unsupported workspace schemaVersion %d (expected %d)", m.SchemaVersion, WorkspaceSchemaVersionV2)
	}
	if hasControlChars(m.Name) || hasControlChars(m.Runtime) || hasControlChars(m.Editor) {
		return errors.New("workspace manifest contains control characters")
	}
	if err := validateWorkspaceDomain(m.Domain); err != nil {
		return err
	}
	if m.ProxyPort != 0 && (m.ProxyPort < 1 || m.ProxyPort > 65535) {
		return fmt.Errorf("invalid workspace proxyPort %d", m.ProxyPort)
	}
	if err := validateRelativeWorkspacePath("docRoot", m.DocRoot); err != nil {
		return err
	}
	if err := validateWorkspaceRuntimes(m.Runtimes); err != nil {
		return err
	}
	for _, svc := range m.Services {
		trimmed := strings.TrimSpace(svc)
		if !serviceIDPattern.MatchString(strings.ToLower(trimmed)) {
			return fmt.Errorf("invalid workspace service id %q", svc)
		}
	}
	for i, w := range m.Watchers {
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
	for i, task := range m.Tasks {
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
	if err := validateWorkspaceDatabase(m.Database); err != nil {
		return err
	}
	if err := validateWorkspaceEnv(m.Env); err != nil {
		return err
	}
	for i, r := range m.Routes {
		p := strings.TrimSpace(r.Path)
		if p == "" || !strings.HasPrefix(p, "/") || hasControlChars(p) || hasControlChars(r.Target) || hasControlChars(r.ProxyPass) || hasControlChars(r.Description) {
			return fmt.Errorf("invalid workspace route at index %d", i)
		}
	}
	for k, v := range m.Hooks {
		if strings.TrimSpace(k) == "" || hasControlChars(k) || hasControlChars(v) {
			return fmt.Errorf("invalid workspace hook %q", k)
		}
	}
	for _, lf := range m.LogFiles {
		if strings.TrimSpace(lf) == "" {
			return errors.New("workspace logFiles entry cannot be empty")
		}
		if err := validateRelativeWorkspacePath("logFile", lf); err != nil {
			return err
		}
	}
	return nil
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

func validateWorkspaceRuntimes(rt WorkspaceRuntimesV2) error {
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

func validateWorkspaceDatabase(db *WorkspaceDatabaseV2) error {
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
