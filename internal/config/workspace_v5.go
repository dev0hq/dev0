package config

import (
	"fmt"
	"strings"
)

// WorkspaceOverlay defines a declarative per-environment overlay inside .dev0.json manifests.
// Overlays contain only non-secret identifiers and references; credentials stay in the OS keyring.
// Retained in workspace_v5.go for shared type compatibility (v5 direct migration retired in v10.0.0).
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

func validateWorkspaceOverlays(overlays map[string]WorkspaceOverlay) error {
	for name, ov := range overlays {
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

// WorkspaceManifestV5 is retained solely as a retired stub type; v5 direct adaptation was removed in v10.0.0.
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

// ParseWorkspaceManifestV5 always rejects v5 and older manifests (retired in v10.0.0).
func ParseWorkspaceManifestV5(data []byte) (*WorkspaceManifestV5, bool, error) {
	version, err := peekWorkspaceSchemaVersion(data)
	if err != nil {
		return nil, false, err
	}
	if version < 0 {
		return nil, false, fmt.Errorf("invalid workspace schemaVersion %d", version)
	}
	if version > WorkspaceSchemaVersionV5 {
		return nil, false, fmt.Errorf("unsupported workspace schemaVersion %d (max supported: %d)", version, WorkspaceSchemaVersionV5)
	}
	return nil, false, errWorkspaceLegacyUnsupported(version)
}

// LoadWorkspaceManifestV5 rejects v5 and older manifests (retired in v10.0.0).
func LoadWorkspaceManifestV5(projectDir string) (*WorkspaceManifestV5, bool, error) {
	data, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return nil, false, fmt.Errorf("read workspace manifest: %w", err)
	}
	return ParseWorkspaceManifestV5(data)
}

// MigrateWorkspaceFileV5 rejects v5 and older manifests (retired in v10.0.0).
func MigrateWorkspaceFileV5(projectDir string) error {
	raw, err := readWorkspaceManifestBytes(projectDir)
	if err != nil {
		return fmt.Errorf("read workspace manifest: %w", err)
	}
	version, err := peekWorkspaceSchemaVersion(raw)
	if err != nil {
		return err
	}
	return errWorkspaceLegacyUnsupported(version)
}
