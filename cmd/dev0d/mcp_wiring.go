package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// DaemonMCPWiring holds the Wails-free daemon-hosted MCP Hub v3 controller and shutdown hook.
// Callers in cmd/dev0d/main.go pass Handler into daemon.IPCv7Deps{MCP: wiring.Handler}
// and defer wiring.Close().
type DaemonMCPWiring struct {
	Handler daemon.MCPDaemonHandler
	Hub     *daemon.MCPHubV3
	Close   func() error
}

// WireDaemonMCP constructs a Wails-free daemon.MCPHubV3 with IPC-relayed GUI approval
// routing (mcp.approval.request / mcp.approval.resolve) and registers optional lifecycle
// RPCs (`mcp.hub.start`, `mcp.hub.stop`). Mutating calls strictly fail closed with
// daemon.ErrMCPNoGUIApprover when no GUI approver window is registered.
func WireDaemonMCP(srv *daemon.Server, owned bool, mode string, backend daemon.MCPBackend) (*DaemonMCPWiring, error) {
	if srv == nil {
		return nil, errors.New("daemon server cannot be nil")
	}
	hub := daemon.NewMCPHubV3(daemon.MCPHubV3Config{
		Owned:     owned,
		Mode:      mode,
		Backend:   backend,
		IPCServer: srv,
		Redact:    store.Redact,
	})
	if err := srv.Register("mcp.hub.start", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Mode string `json:"mode,omitempty"`
			Port int    `json:"port,omitempty"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, errors.New("invalid mcp.hub.start params")
			}
		}
		st, token, err := hub.Start(req.Mode, req.Port)
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": st, "token": token}, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.hub.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		if err := hub.Stop(); err != nil {
			return nil, err
		}
		return hub.Status(), nil
	}); err != nil {
		return nil, err
	}
	return &DaemonMCPWiring{
		Handler: hub,
		Hub:     hub,
		Close:   hub.Stop,
	}, nil
}

// wireDaemonMCPFromRuntime builds a Wails-free MCP backend backed by daemonRuntimeHost
// and returns the ready-to-register DaemonMCPWiring for cmd/dev0d/main.go.
func wireDaemonMCPFromRuntime(srv *daemon.Server, owned bool, ver string, cfg config.Config, host *daemonRuntimeHost, logFn func(source, level, msg string)) (*DaemonMCPWiring, error) {
	mode := daemon.MCPModeReadOnly
	if strings.EqualFold(strings.TrimSpace(cfg.MCP.Mode), daemon.MCPModeInteractiveWrite) {
		mode = daemon.MCPModeInteractiveWrite
	}
	backend := &dev0dMCPBackend{
		version: ver,
		host:    host,
		logFn:   logFn,
	}
	return WireDaemonMCP(srv, owned, mode, backend)
}

type dev0dMCPBackend struct {
	version string
	host    *daemonRuntimeHost
	logFn   func(source, level, msg string)
}

func (b *dev0dMCPBackend) Version() string { return b.version }

func (b *dev0dMCPBackend) ListTools() []daemon.MCPToolSpec {
	return []daemon.MCPToolSpec{
		{
			Name:        "services_status",
			Description: "Return live status of managed local services (read-only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "sites_list",
			Description: "List discovered local .test sites (read-only).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			Name:        "logs_tail",
			Description: "Tail recent secret-redacted log entries (max 200).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": map[string]any{"type": "string"},
					"limit":  map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "service_restart",
			Description: "Restart a managed local service (interactive-write; relayed GUI approval required).",
			InputSchema: map[string]any{
				"type":     "object",
				"required": []string{"serviceId"},
				"properties": map[string]any{
					"serviceId": map[string]any{"type": "string"},
				},
			},
			Mutating: true,
		},
	}
}

func (b *dev0dMCPBackend) loadConfig() config.Config {
	if b.host == nil {
		return config.Config{}
	}
	cfg, err := config.Load(b.host.paths)
	if err != nil {
		return config.Defaults(b.host.paths)
	}
	return cfg
}

func (b *dev0dMCPBackend) CallTool(_ context.Context, name string, args map[string]any) (any, error) {
	if b.host == nil {
		return nil, errors.New("daemon runtime host unavailable")
	}
	switch name {
	case "services_status":
		if b.host.mgr == nil {
			return []any{}, nil
		}
		return b.host.mgr.ListStatuses(), nil
	case "sites_list":
		cfg := b.loadConfig()
		return vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, b.host.paths.CertsDir), nil
	case "logs_tail":
		if b.host.logBuf == nil {
			return []any{}, nil
		}
		src := "all"
		limit := 50
		if v, ok := args["source"].(string); ok && strings.TrimSpace(v) != "" {
			src = strings.TrimSpace(v)
		}
		if v, ok := args["limit"].(float64); ok && int(v) > 0 {
			limit = min(int(v), 200)
		}
		return b.host.logBuf.Query(src, "", "", limit), nil
	case "service_restart":
		sid, _ := args["serviceId"].(string)
		sid = strings.TrimSpace(sid)
		if sid == "" {
			return nil, errors.New("serviceId is required")
		}
		if b.host.mgr == nil {
			return nil, errors.New("service manager unavailable")
		}
		return b.host.mgr.Restart(sid)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (b *dev0dMCPBackend) ListResources() []daemon.MCPResourceSpec {
	return []daemon.MCPResourceSpec{
		{URI: "dev0://sites", Name: "Local Sites", Description: "Discovered local .test sites.", MimeType: "application/json"},
		{URI: "dev0://services", Name: "Services Status", Description: "Live managed service statuses.", MimeType: "application/json"},
		{URI: "dev0://logs/recent", Name: "Recent Logs", Description: "Last 100 secret-redacted dev0d log entries.", MimeType: "application/json"},
	}
}

func (b *dev0dMCPBackend) ReadResource(ctx context.Context, uri string) (any, error) {
	switch uri {
	case "dev0://sites":
		return b.CallTool(ctx, "sites_list", nil)
	case "dev0://services":
		return b.CallTool(ctx, "services_status", nil)
	case "dev0://logs/recent":
		return b.CallTool(ctx, "logs_tail", map[string]any{"limit": float64(100)})
	default:
		return nil, fmt.Errorf("resource not found: %s", uri)
	}
}

func (b *dev0dMCPBackend) ListPrompts() []daemon.MCPPromptSpec {
	return []daemon.MCPPromptSpec{
		{
			Name:        "diagnose_site",
			Description: "Diagnose a local dev0 site using status, services, and recent logs.",
			Arguments:   []daemon.MCPPromptArg{{Name: "domain", Description: "Optional local site domain.", Required: false}},
		},
	}
}

func (b *dev0dMCPBackend) GetPrompt(name string, args map[string]string) (map[string]any, error) {
	if name != "diagnose_site" {
		return nil, fmt.Errorf("unknown prompt %q", name)
	}
	target := "local dev0 sites"
	if args != nil && strings.TrimSpace(args["domain"]) != "" {
		target = fmt.Sprintf("local site %q", store.Redact(strings.TrimSpace(args["domain"])))
	}
	return map[string]any{
		"description": "Diagnose a local dev0 site using status, services, and recent logs.",
		"messages": []map[string]any{
			{
				"role":    "user",
				"content": map[string]any{"type": "text", "text": fmt.Sprintf("Diagnose %s using dev0://sites, dev0://services, and dev0://logs/recent.", target)},
			},
		},
	}, nil
}

func (b *dev0dMCPBackend) IsProdCall(_ string, rawArgs json.RawMessage) bool {
	if len(rawArgs) == 0 {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal(rawArgs, &args); err != nil {
		return true
	}
	if v, ok := args["confirmProd"].(bool); ok && v {
		return true
	}
	for _, key := range []string{"env", "environment", "overlay", "serviceId"} {
		if val, ok := args[key].(string); ok && db.IsProdEnv(val) {
			return true
		}
	}
	return false
}

func (b *dev0dMCPBackend) Audit(tool, mode, status, summary string) {
	if b.logFn != nil {
		b.logFn("mcp", "info", fmt.Sprintf("tool=%s mode=%s status=%s %s", store.Redact(tool), mode, status, store.Redact(summary)))
	}
}
