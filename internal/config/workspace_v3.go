package config

// Compatibility type aliases so subsystems referencing v3 workspace sub-structs stay source-compatible.
type (
	WorkspaceRuntimesV2 = WorkspaceRuntimes
	WorkspaceDatabaseV2 = WorkspaceDatabase
	WorkspaceTaskV2     = WorkspaceTask
	WorkspaceRouteV2    = WorkspaceRoute
	WorkspaceRemoteV3   = WorkspaceRemote
	WorkspaceProxyV3    = WorkspaceProxy
)

// WorkspaceManifestV3 is the legacy .dev0.json v3 workspace schema retained solely
// for lossless v3 -> v4 auto-adaptation and migration.
type WorkspaceManifestV3 struct {
	SchemaVersion int                `json:"schemaVersion"`
	Name          string             `json:"name,omitempty"`
	Domain        string             `json:"domain,omitempty"`
	Runtime       string             `json:"runtime,omitempty"`
	Editor        string             `json:"editor,omitempty"`
	ProxyPort     int                `json:"proxyPort,omitempty"`
	DocRoot       string             `json:"docRoot,omitempty"`
	Runtimes      WorkspaceRuntimes  `json:"runtimes,omitempty"`
	Services      []string           `json:"services,omitempty"`
	Watchers      []WatcherSpec      `json:"watchers,omitempty"`
	Tasks         []WorkspaceTask    `json:"tasks,omitempty"`
	Database      *WorkspaceDatabase `json:"database,omitempty"`
	Env           map[string]string  `json:"env,omitempty"`
	Routes        []WorkspaceRoute   `json:"routes,omitempty"`
	Hooks         map[string]string  `json:"hooks,omitempty"`
	LogFiles      []string           `json:"logFiles,omitempty"`
	Remote        *WorkspaceRemote   `json:"remote,omitempty"`
	Proxy         *WorkspaceProxy    `json:"proxy,omitempty"`
}

// AdaptWorkspaceManifestV3 converts a v3 WorkspaceManifestV3 into WorkspaceManifestV4 losslessly.
func AdaptWorkspaceManifestV3(v3 WorkspaceManifestV3) *WorkspaceManifestV4 {
	out := &WorkspaceManifestV4{
		SchemaVersion: WorkspaceSchemaVersionV4,
		Name:          v3.Name,
		Domain:        v3.Domain,
		Runtime:       v3.Runtime,
		Editor:        v3.Editor,
		ProxyPort:     v3.ProxyPort,
		DocRoot:       v3.DocRoot,
		Runtimes:      v3.Runtimes,
	}
	if v3.Services != nil {
		out.Services = append([]string(nil), v3.Services...)
	}
	if v3.Watchers != nil {
		out.Watchers = append([]WatcherSpec(nil), v3.Watchers...)
	}
	if v3.Tasks != nil {
		out.Tasks = append([]WorkspaceTask(nil), v3.Tasks...)
	}
	if v3.Database != nil {
		dbCopy := *v3.Database
		out.Database = &dbCopy
	}
	if v3.Env != nil {
		out.Env = make(map[string]string, len(v3.Env))
		for k, v := range v3.Env {
			out.Env[k] = v
		}
	}
	if v3.Routes != nil {
		out.Routes = append([]WorkspaceRoute(nil), v3.Routes...)
	}
	if v3.Hooks != nil {
		out.Hooks = make(map[string]string, len(v3.Hooks))
		for k, v := range v3.Hooks {
			out.Hooks[k] = v
		}
	}
	if v3.LogFiles != nil {
		out.LogFiles = append([]string(nil), v3.LogFiles...)
	}
	if v3.Remote != nil {
		remCopy := *v3.Remote
		out.Remote = &remCopy
	}
	if v3.Proxy != nil {
		pxCopy := *v3.Proxy
		out.Proxy = &pxCopy
	}
	return out
}
