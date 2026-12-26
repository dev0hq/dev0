package app

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ErrPluginNotApproved is returned when attempting to start or call an unapproved plugin.
var ErrPluginNotApproved = errors.New("plugin is not approved")

// ErrPluginCapabilityDenied is returned when a plugin invokes a capability bridge it was not granted.
var ErrPluginCapabilityDenied = errors.New("plugin capability denied")

// PluginApproval records a user-approved Tier B plugin digest and capability snapshot.
type PluginApproval struct {
	ID           string   `json:"id"`
	SHA256       string   `json:"sha256"`
	Capabilities []string `json:"capabilities"`
	ApprovedAt   string   `json:"approvedAt"`
	AutoStart    bool     `json:"autoStart"`
}

// PluginPanelUpdateEvent is published whenever a Protocol v3 plugin streams a validated ui.panel.update notification.
type PluginPanelUpdateEvent struct {
	PluginID string                    `json:"pluginId"`
	Schema   plugins.PluginPanelSchema `json:"schema"`
}

// PluginTabUpdateEvent is published whenever a Protocol v4+ plugin streams a validated ui.tab.update notification.
type PluginTabUpdateEvent struct {
	PluginID string                `json:"pluginId"`
	Tab      plugins.PluginTabSpec `json:"tab"`
}

// PluginInfo combines discovered plugin metadata, approval status, digest verification, and runtime state.
type PluginInfo struct {
	Manifest        plugins.PluginManifest `json:"manifest"`
	Dir             string                 `json:"dir"`
	ProtocolVersion int                    `json:"protocolVersion,omitempty"`
	Approved        bool                   `json:"approved"`
	ApprovedSHA256  string                 `json:"approvedSha256,omitempty"`
	ApprovedCaps    []string               `json:"approvedCapabilities,omitempty"`
	ApprovedAt      string                 `json:"approvedAt,omitempty"`
	AutoStart       bool                   `json:"autoStart"`
	DigestOK        bool                   `json:"digestOk"`
	VerifyError     string                 `json:"verifyError,omitempty"`
	Running         bool                   `json:"running"`
	State           plugins.PluginState    `json:"state"`
	PID             int                    `json:"pid,omitempty"`
	LastStderr      string                 `json:"lastStderr,omitempty"`
	LastError       string                 `json:"lastError,omitempty"`
}

// PluginVerifyResult reports SHA-256 and approval verification for a single plugin.
type PluginVerifyResult struct {
	ID       string `json:"id"`
	Approved bool   `json:"approved"`
	DigestOK bool   `json:"digestOk"`
	CapsOK   bool   `json:"capsOk"`
	Error    string `json:"error,omitempty"`
}

// PluginsModule manages Tier A declarative packs.d/ presets and approved Tier B stdio JSON-RPC plugins.
type PluginsModule struct {
	mu         sync.RWMutex
	active     bool
	deps       Deps
	supervisor *plugins.Supervisor
	api        *PluginsAPI
}

// NewPluginsModule constructs the Plugins module (disabled by default).
func NewPluginsModule() *PluginsModule {
	m := &PluginsModule{}
	m.api = &PluginsAPI{m: m}
	return m
}

func (m *PluginsModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "plugins",
		Label:          "Plugins",
		Description:    "Declarative extension packs and approved local plugins",
		Icon:           "plugins",
		Order:          105,
		DefaultEnabled: false,
	}
}

func (m *PluginsModule) Migrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS plugin_approvals (
				id TEXT PRIMARY KEY,
				sha256 TEXT NOT NULL,
				capabilities_json TEXT NOT NULL,
				approved_at TEXT NOT NULL
			);`,
		},
		{
			Version: 2,
			DDL: `ALTER TABLE plugin_approvals ADD COLUMN auto_start INTEGER NOT NULL DEFAULT 0;
			CREATE TABLE IF NOT EXISTS plugin_registry_bookmarks (
				id TEXT PRIMARY KEY,
				name TEXT NOT NULL,
				url TEXT NOT NULL UNIQUE,
				created_at TEXT NOT NULL
			);`,
		},
	}
}

func (m *PluginsModule) Init(deps Deps) error {
	logFn := deps.Log
	sup := plugins.NewSupervisor(plugins.SupervisorConfig{
		Redact: store.Redact,
		OnLog: func(pluginID, level, message string) {
			if logFn != nil {
				logFn("plugin:"+pluginID, level, message)
			}
		},
		OnHostQuery: func(_ context.Context, pluginID string, req plugins.HostQueryRequest) (any, error) {
			d, _, err := m.state()
			if err != nil {
				return nil, err
			}
			plugin, err := findDiscoveredPlugin(d.Paths.BaseDir, pluginID)
			if err != nil {
				return nil, err
			}
			if err := checkPluginApproved(d.DB, plugin); err != nil {
				return nil, err
			}
			snap := buildPluginContextSnapshot(d, plugin, req.Limit)
			switch req.Scope {
			case "sites":
				return snap.Sites, nil
			case "services":
				return snap.Services, nil
			case "logs":
				return snap.Logs, nil
			default:
				return snap, nil
			}
		},
		OnPanelUpdate: func(pluginID string, schema plugins.PluginPanelSchema) {
			d, _, err := m.state()
			if err != nil {
				return
			}
			ev := PluginPanelUpdateEvent{PluginID: pluginID, Schema: schema}
			Publish(d.Bus, "plugins:panel-update", ev)
			if d.EventsEmit != nil {
				d.EventsEmit("plugins:panel-update", ev)
			}
		},
		OnTabUpdate: func(pluginID string, tab plugins.PluginTabSpec) {
			d, _, err := m.state()
			if err != nil {
				return
			}
			ev := PluginTabUpdateEvent{PluginID: pluginID, Tab: tab}
			Publish(d.Bus, "plugins:tab-update", ev)
			if d.EventsEmit != nil {
				d.EventsEmit("plugins:tab-update", ev)
			}
		},
	})
	m.mu.Lock()
	m.deps = deps
	m.supervisor = sup
	m.active = true
	m.mu.Unlock()
	return nil
}

func (m *PluginsModule) Close() error {
	m.mu.Lock()
	sup := m.supervisor
	m.supervisor = nil
	m.active = false
	m.mu.Unlock()
	if sup != nil {
		sup.StopAll()
	}
	return nil
}

func (m *PluginsModule) Service() application.Service { return application.NewService(m.api) }

func (m *PluginsModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "plugins",
			Summary: "Manage extension packs and plugins: plugins <list|packs|verify|start|stop|approve|revoke|uninstall> [...]",
			Run:     m.runPluginsCLI,
		},
	}
}

func (m *PluginsModule) state() (Deps, *plugins.Supervisor, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.active {
		return Deps{}, nil, moduleDisabledError("plugins")
	}
	return m.deps, m.supervisor, nil
}

// PluginsAPI exposes Wails RPC methods for declarative packs and approved out-of-process plugins.
type PluginsAPI struct{ m *PluginsModule }

func (api *PluginsAPI) ListPacks() ([]plugins.Pack, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return plugins.LoadPacks(deps.Paths.BaseDir)
}

func (api *PluginsAPI) ListPlugins() ([]PluginInfo, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	discovered, err := plugins.DiscoverPlugins(deps.Paths.BaseDir)
	if err != nil {
		return nil, err
	}
	approvals, err := loadPluginApprovals(deps.DB)
	if err != nil {
		return nil, err
	}
	out := make([]PluginInfo, 0, len(discovered))
	for _, p := range discovered {
		info := PluginInfo{
			Manifest:        p.Manifest,
			Dir:             p.Dir,
			ProtocolVersion: p.Manifest.EffectiveProtocolVersion(),
			State:           plugins.StateStopped,
		}
		if err := plugins.VerifyPluginBinarySHA256(p.Dir, p.Manifest); err != nil {
			info.VerifyError = err.Error()
		} else {
			info.DigestOK = true
		}
		if app, ok := approvals[p.Manifest.ID]; ok {
			info.Approved, info.ApprovedSHA256 = true, app.SHA256
			info.ApprovedCaps, info.ApprovedAt = app.Capabilities, app.ApprovedAt
			info.AutoStart = app.AutoStart
		}
		if sup != nil {
			if st, ok := sup.Status(p.Manifest.ID); ok {
				info.State, info.Running, info.PID = st.State, st.State == plugins.StateRunning, st.PID
				if st.ProtocolVersion > 0 {
					info.ProtocolVersion = st.ProtocolVersion
				}
				info.LastStderr, info.LastError = st.LastStderr, st.LastError
			}
		}
		out = append(out, info)
	}
	return out, nil
}

func (api *PluginsAPI) ApprovePlugin(id string) (PluginApproval, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return PluginApproval{}, err
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, id)
	if err != nil {
		return PluginApproval{}, err
	}
	if err := plugins.VerifyPluginBinarySHA256(plugin.Dir, plugin.Manifest); err != nil {
		return PluginApproval{}, err
	}
	caps := normalizeCapabilities(plugin.Manifest.Capabilities)
	capsJSON, err := json.Marshal(caps)
	if err != nil {
		return PluginApproval{}, fmt.Errorf("encode plugin capabilities: %w", err)
	}
	approval := PluginApproval{
		ID:           plugin.Manifest.ID,
		SHA256:       strings.ToLower(strings.TrimSpace(plugin.Manifest.SHA256)),
		Capabilities: caps,
		ApprovedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return PluginApproval{}, fmt.Errorf("plugin database is unavailable")
	}
	if _, err := deps.DB.SQL().Exec(
		`INSERT INTO plugin_approvals (id, sha256, capabilities_json, approved_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET sha256 = excluded.sha256, capabilities_json = excluded.capabilities_json, approved_at = excluded.approved_at`,
		approval.ID, approval.SHA256, string(capsJSON), approval.ApprovedAt,
	); err != nil {
		return PluginApproval{}, fmt.Errorf("persist plugin approval: %w", err)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("approved plugin %s (sha256 %s...)", approval.ID, approval.SHA256[:min(12, len(approval.SHA256))]))
	}
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return approval, nil
}

func (api *PluginsAPI) RevokePlugin(id string) error {
	deps, sup, err := api.m.state()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return err
	}
	if sup != nil {
		if err := sup.Stop(cleanID); err != nil && deps.Log != nil {
			deps.Log("plugins", "warn", fmt.Sprintf("stopping plugin %s during revoke: %v", cleanID, err))
		}
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("plugin database is unavailable")
	}
	if _, err := deps.DB.SQL().Exec(`DELETE FROM plugin_approvals WHERE id = ?`, cleanID); err != nil {
		return fmt.Errorf("revoke plugin approval: %w", err)
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("revoked plugin %s", cleanID))
	}
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return nil
}

func (api *PluginsAPI) StartPlugin(id string) (plugins.PluginStatus, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return plugins.PluginStatus{}, err
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, id)
	if err != nil {
		return plugins.PluginStatus{}, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return plugins.PluginStatus{}, err
	}
	if sup == nil {
		return plugins.PluginStatus{}, fmt.Errorf("plugin supervisor unavailable")
	}
	st, err := sup.Start(nonNilContext(deps.StopCtx), plugin)
	if err != nil {
		return plugins.PluginStatus{}, err
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("started plugin %s (pid %d)", st.ID, st.PID))
	}
	api.m.pushContextAsync(deps, sup, plugin)
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return st, nil
}

func (api *PluginsAPI) StopPlugin(id string) error {
	deps, sup, err := api.m.state()
	if err != nil {
		return err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return err
	}
	if sup == nil {
		return nil
	}
	if err := sup.Stop(cleanID); err != nil {
		return err
	}
	if deps.OnMCPToolsChanged != nil {
		deps.OnMCPToolsChanged()
	}
	return nil
}

const pluginActionMethodPrefix = "action."

func isAllowedPluginActionMethod(method string) bool {
	if !strings.HasPrefix(method, pluginActionMethodPrefix) {
		return false
	}
	suffix := method[len(pluginActionMethodPrefix):]
	if len(suffix) == 0 || len(suffix) > 64 {
		return false
	}
	for i := 0; i < len(suffix); i++ {
		c := suffix[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlnum {
			return false
		}
		if !isAlnum && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func (api *PluginsAPI) CallPluginAction(id, method string, params json.RawMessage) (json.RawMessage, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return nil, err
	}
	cleanMethod := strings.TrimSpace(method)
	if !isAllowedPluginActionMethod(cleanMethod) {
		return nil, fmt.Errorf("plugin action method %q must use the %q namespace", method, pluginActionMethodPrefix)
	}
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, cleanID)
	if err != nil {
		return nil, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return nil, err
	}
	if sup == nil {
		return nil, fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	var p any
	if len(strings.TrimSpace(string(params))) > 0 {
		p = params
	}
	return sup.Call(ctx, cleanID, cleanMethod, p)
}

// QueryPluginDB forwards a bounded query to an approved db:driver plugin after Safe Mode checks.
func (api *PluginsAPI) QueryPluginDB(pluginID, query string) (json.RawMessage, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return nil, err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapDBDriver)
	if err != nil {
		return nil, err
	}
	if len(query) > plugins.MaxPluginQueryBytes {
		return nil, fmt.Errorf("plugin query exceeds %d byte limit", plugins.MaxPluginQueryBytes)
	}
	if strings.ContainsRune(query, '\x00') {
		return nil, fmt.Errorf("plugin query must not contain null byte")
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return nil, fmt.Errorf("plugin query is empty")
	}
	safeMode := true
	if deps.Config != nil {
		safeMode = deps.Config().SafeModeDefault
	}
	if safeMode {
		if err := db.ValidateQuery(trimmed, false, true); err != nil {
			return nil, err
		}
		if err := plugins.CheckPluginDBQueryNoSQL(trimmed, true); err != nil {
			return nil, err
		}
	}
	if sup == nil {
		return nil, fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	return sup.Call(ctx, plugin.Manifest.ID, "db.query", map[string]string{"query": trimmed})
}

// RenderPluginPanel calls ui.panel on an approved ui:panel plugin and strictly validates the schema (zero raw HTML).
func (api *PluginsAPI) RenderPluginPanel(pluginID string) (plugins.PluginPanelSchema, error) {
	deps, sup, err := api.m.state()
	if err != nil {
		return plugins.PluginPanelSchema{}, err
	}
	plugin, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapUIPanel)
	if err != nil {
		return plugins.PluginPanelSchema{}, err
	}
	if sup == nil {
		return plugins.PluginPanelSchema{}, fmt.Errorf("plugin supervisor unavailable")
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	params := map[string]any{}
	if hasAnyReadCapability(plugin.Manifest.Capabilities) {
		params["context"] = buildPluginContextSnapshot(deps, plugin, defaultPluginContextLogs)
	}
	raw, err := sup.Call(ctx, plugin.Manifest.ID, "ui.panel", params)
	if err != nil {
		return plugins.PluginPanelSchema{}, err
	}
	return plugins.ParseAndValidatePanelSchema(raw)
}

// ProxyPluginLoopbackHTTP executes a strictly loopback-only HTTP request on behalf of an approved http:loopback plugin.
func (api *PluginsAPI) ProxyPluginLoopbackHTTP(pluginID, method, rawURL, body string) (plugins.LoopbackHTTPResponse, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return plugins.LoopbackHTTPResponse{}, err
	}
	if _, err := requireApprovedPluginCapability(deps, pluginID, plugins.CapHTTPLoopback); err != nil {
		return plugins.LoopbackHTTPResponse{}, err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), plugins.DefaultRPCTimeout)
	defer cancel()
	return plugins.DoLoopbackHTTP(ctx, method, rawURL, body)
}

// ListPluginRegistry fetches and validates a read-only registry index JSON (1 MiB cap, HTTPS/loopback/file).
func (api *PluginsAPI) ListPluginRegistry(indexURL string) ([]plugins.RegistryEntry, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return plugins.FetchRegistryIndex(nonNilContext(deps.StopCtx), indexURL)
}

// InstallFromRegistry downloads, verifies SHA-256 in constant time, and installs an entry without auto-enabling or auto-approving.
func (api *PluginsAPI) InstallFromRegistry(entry plugins.RegistryEntry) (plugins.RegistryInstallResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return plugins.RegistryInstallResult{}, err
	}
	res, err := plugins.InstallRegistryEntry(nonNilContext(deps.StopCtx), deps.Paths.BaseDir, entry)
	if err != nil {
		return plugins.RegistryInstallResult{}, err
	}
	if deps.Log != nil {
		deps.Log("plugins", "ok", fmt.Sprintf("installed %s %s@%s from registry (unapproved)", res.Kind, res.ID, res.Version))
	}
	if res.Kind == plugins.RegistryKindPack {
		if packRes, perr := plugins.LoadPacksDetailed(deps.Paths.BaseDir); perr == nil {
			notifyPacksReloaded(deps, packRes)
		}
	}
	return res, nil
}

func requireApprovedPluginCapability(deps Deps, id, capability string) (plugins.DiscoveredPlugin, error) {
	plugin, err := findDiscoveredPlugin(deps.Paths.BaseDir, id)
	if err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	if err := checkPluginApproved(deps.DB, plugin); err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	if !slices.Contains(plugin.Manifest.Capabilities, capability) {
		return plugins.DiscoveredPlugin{}, fmt.Errorf("%w: plugin %q lacks required capability %q", ErrPluginCapabilityDenied, plugin.Manifest.ID, capability)
	}
	return plugin, nil
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (api *PluginsAPI) verifyPlugins(targetID string) ([]PluginVerifyResult, error) {
	deps, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	var list []plugins.DiscoveredPlugin
	if targetID != "" {
		p, err := findDiscoveredPlugin(deps.Paths.BaseDir, targetID)
		if err != nil {
			return nil, err
		}
		list = []plugins.DiscoveredPlugin{p}
	} else {
		list, err = plugins.DiscoverPlugins(deps.Paths.BaseDir)
		if err != nil {
			return nil, err
		}
	}
	approvals, err := loadPluginApprovals(deps.DB)
	if err != nil {
		return nil, err
	}
	results := make([]PluginVerifyResult, 0, len(list))
	for _, p := range list {
		res := PluginVerifyResult{ID: p.Manifest.ID}
		if err := plugins.VerifyPluginBinarySHA256(p.Dir, p.Manifest); err != nil {
			res.Error = err.Error()
		} else {
			res.DigestOK = true
		}
		if app, ok := approvals[p.Manifest.ID]; ok {
			res.Approved = true
			res.CapsOK = slices.Equal(normalizeCapabilities(app.Capabilities), normalizeCapabilities(p.Manifest.Capabilities))
			if res.DigestOK && !digestsEqual(app.SHA256, p.Manifest.SHA256) {
				res.DigestOK = false
				res.Error = fmt.Sprintf("plugin %q digest differs from approved sha256", p.Manifest.ID)
			} else if res.DigestOK && !res.CapsOK {
				res.Error = fmt.Sprintf("plugin %q capabilities differ from approved set", p.Manifest.ID)
			}
		}
		results = append(results, res)
	}
	return results, nil
}

func findDiscoveredPlugin(baseDir, id string) (plugins.DiscoveredPlugin, error) {
	cleanID := strings.TrimSpace(id)
	if err := plugins.ValidateID(cleanID); err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	list, err := plugins.DiscoverPlugins(baseDir)
	if err != nil {
		return plugins.DiscoveredPlugin{}, err
	}
	for _, p := range list {
		if p.Manifest.ID == cleanID {
			return p, nil
		}
	}
	return plugins.DiscoveredPlugin{}, fmt.Errorf("plugin %q not found", cleanID)
}

func checkPluginApproved(db *store.DB, plugin plugins.DiscoveredPlugin) error {
	approval, ok, err := getPluginApproval(db, plugin.Manifest.ID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%w: %s", ErrPluginNotApproved, plugin.Manifest.ID)
	}
	if !digestsEqual(approval.SHA256, plugin.Manifest.SHA256) {
		return fmt.Errorf("plugin %q sha256 does not match approved digest", plugin.Manifest.ID)
	}
	if !slices.Equal(normalizeCapabilities(approval.Capabilities), normalizeCapabilities(plugin.Manifest.Capabilities)) {
		return fmt.Errorf("plugin %q capabilities do not match approved set", plugin.Manifest.ID)
	}
	return plugins.VerifyPluginBinarySHA256(plugin.Dir, plugin.Manifest)
}

func getPluginApproval(db *store.DB, id string) (PluginApproval, bool, error) {
	if db == nil || db.SQL() == nil {
		return PluginApproval{}, false, fmt.Errorf("plugin database is unavailable")
	}
	var a PluginApproval
	var capsJSON string
	var autoStartInt int
	err := db.SQL().QueryRow(
		`SELECT id, sha256, capabilities_json, approved_at, COALESCE(auto_start, 0) FROM plugin_approvals WHERE id = ?`,
		id,
	).Scan(&a.ID, &a.SHA256, &capsJSON, &a.ApprovedAt, &autoStartInt)
	if errors.Is(err, sql.ErrNoRows) {
		return PluginApproval{}, false, nil
	}
	if err != nil {
		return PluginApproval{}, false, fmt.Errorf("query plugin approval: %w", err)
	}
	a.AutoStart = autoStartInt != 0
	if err := json.Unmarshal([]byte(capsJSON), &a.Capabilities); err != nil {
		return PluginApproval{}, false, fmt.Errorf("decode approved capabilities: %w", err)
	}
	return a, true, nil
}

func loadPluginApprovals(db *store.DB) (map[string]PluginApproval, error) {
	out := make(map[string]PluginApproval)
	if db == nil || db.SQL() == nil {
		return out, nil
	}
	rows, err := db.SQL().Query(`SELECT id, sha256, capabilities_json, approved_at, COALESCE(auto_start, 0) FROM plugin_approvals`)
	if err != nil {
		return nil, fmt.Errorf("list plugin approvals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var a PluginApproval
		var capsJSON string
		var autoStartInt int
		if err := rows.Scan(&a.ID, &a.SHA256, &capsJSON, &a.ApprovedAt, &autoStartInt); err != nil {
			return nil, fmt.Errorf("scan plugin approval: %w", err)
		}
		a.AutoStart = autoStartInt != 0
		if err := json.Unmarshal([]byte(capsJSON), &a.Capabilities); err != nil {
			return nil, fmt.Errorf("decode approved capabilities for %s: %w", a.ID, err)
		}
		out[a.ID] = a
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate plugin approvals: %w", err)
	}
	return out, nil
}

func normalizeCapabilities(caps []string) []string {
	if len(caps) == 0 {
		return []string{}
	}
	out := make([]string, len(caps))
	copy(out, caps)
	slices.Sort(out)
	return out
}

func digestsEqual(a, b string) bool {
	aa := strings.ToLower(strings.TrimSpace(a))
	bb := strings.ToLower(strings.TrimSpace(b))
	if len(aa) != len(bb) || len(aa) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(aa), []byte(bb)) == 1
}
