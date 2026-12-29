package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/mcpcore"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

const (
	maxDaemonMCPDBObjects  = 500
	maxDaemonMCPDBTriggers = 200
)

// DaemonMCPWiring holds the Wails-free daemon-hosted MCP Hub v3/v4 controller and shutdown hook.
// Callers in cmd/dev0d/main.go pass Handler into daemon.IPCv7Deps{MCP: wiring.Handler}
// and defer wiring.Close().
type DaemonMCPWiring struct {
	Handler daemon.MCPDaemonHandler
	Hub     *daemon.MCPHubV3
	Close   func() error

	tokenMu sync.RWMutex
	token   string
}

func (w *DaemonMCPWiring) setToken(tok string) {
	if w == nil {
		return
	}
	w.tokenMu.Lock()
	w.token = tok
	w.tokenMu.Unlock()
}

// Token returns the active in-memory Bearer token for the daemon-hosted MCP hub,
// or an empty string when stopped. Never log or persist the returned value.
func (w *DaemonMCPWiring) Token() string {
	if w == nil {
		return ""
	}
	if w.Hub != nil {
		return w.Hub.Token()
	}
	w.tokenMu.RLock()
	defer w.tokenMu.RUnlock()
	return w.token
}

func resolveDaemonMCPMode(cfg config.Config) string {
	if strings.EqualFold(strings.TrimSpace(cfg.MCP.Mode), daemon.MCPModeInteractiveWrite) {
		return daemon.MCPModeInteractiveWrite
	}
	return daemon.MCPModeReadOnly
}

// WireDaemonMCP constructs a Wails-free daemon.MCPHubV3 with IPC-relayed GUI approval
// routing (mcp.approval.request / mcp.approval.resolve) and registers lifecycle RPCs
// (`mcp.hub.start`, `mcp.hub.stop`, `mcp.hub.token`). Mutating calls strictly fail closed with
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
	w := &DaemonMCPWiring{
		Handler: hub,
		Hub:     hub,
	}
	w.Close = func() error {
		w.setToken("")
		return hub.Stop()
	}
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
		w.setToken(token)
		return map[string]any{"status": st, "token": token}, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.hub.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		if err := hub.Stop(); err != nil {
			return nil, err
		}
		w.setToken("")
		return hub.Status(), nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.hub.token", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"status": hub.Status(), "token": hub.Token()}, nil
	}); err != nil {
		return nil, err
	}
	return w, nil
}

// wireDaemonMCPFromRuntime builds a Wails-free MCP backend backed by daemonRuntimeHost
// using the canonical mcpcore catalog and auto-starts the loopback hub when owned is true
// (daemon.ownMCP=true).
func wireDaemonMCPFromRuntime(srv *daemon.Server, owned bool, ver string, cfg config.Config, host *daemonRuntimeHost, logFn func(source, level, msg string)) (*DaemonMCPWiring, error) {
	mode := resolveDaemonMCPMode(cfg)
	backend := &dev0dMCPBackend{
		version: ver,
		host:    host,
		logFn:   logFn,
	}
	wiring, err := WireDaemonMCP(srv, owned, mode, backend)
	if err != nil {
		return nil, err
	}
	if owned {
		if _, tok, startErr := wiring.Hub.Start(mode, 0); startErr != nil {
			if logFn != nil {
				logFn("mcp", "warn", fmt.Sprintf("daemon mcp hub autostart failed: %v", store.Redact(startErr.Error())))
			}
		} else {
			wiring.setToken(tok)
		}
	}
	return wiring, nil
}

type dev0dMCPBackend struct {
	version string
	host    *daemonRuntimeHost
	logFn   func(source, level, msg string)
}

func (b *dev0dMCPBackend) Version() string { return b.version }

func (b *dev0dMCPBackend) ListTools() []daemon.MCPToolSpec {
	src := mcpcore.AllTools()
	out := make([]daemon.MCPToolSpec, len(src))
	for i, t := range src {
		out[i] = daemon.MCPToolSpec{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.InputSchema,
			Mutating:    t.Mutating,
		}
	}
	return out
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

func (b *dev0dMCPBackend) loadDBConn(connID string) (store.DBConnection, string, error) {
	if b.host == nil || b.host.db == nil || b.host.sqlMgr == nil {
		return store.DBConnection{}, "", errors.New("daemon database runtime unavailable")
	}
	conn, ok, err := b.host.db.GetDBConnection(strings.TrimSpace(connID))
	if err != nil {
		return store.DBConnection{}, "", err
	}
	if !ok {
		return store.DBConnection{}, "", fmt.Errorf("connection %q not found", connID)
	}
	pw := ""
	if conn.SecretRef != "" && b.host.secret != nil {
		pw, _ = b.host.secret.Get(conn.SecretRef)
	}
	return conn, pw, nil
}

func (b *dev0dMCPBackend) CallTool(ctx context.Context, name string, args map[string]any) (any, error) {
	if b.host == nil {
		return nil, errors.New("daemon runtime host unavailable")
	}
	strArg := func(key string) string {
		if v, ok := args[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	boolArg := func(key string) bool {
		if v, ok := args[key].(bool); ok {
			return v
		}
		return false
	}
	intArg := func(key string, def, maxV int) int {
		if v, ok := args[key].(float64); ok && int(v) > 0 {
			if int(v) > maxV {
				return maxV
			}
			return int(v)
		}
		return def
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
		src := strArg("source")
		if src == "" {
			src = "all"
		}
		lvl := strArg("level")
		if lvl == "" {
			lvl = "all"
		}
		return b.host.logBuf.Query(src, lvl, "", intArg("limit", 50, 200)), nil
	case "service_restart":
		sid := strArg("serviceId")
		if sid == "" {
			return nil, errors.New("serviceId is required")
		}
		if b.host.mgr == nil {
			return nil, errors.New("service manager unavailable")
		}
		return b.host.mgr.Restart(sid)
	case "db_list_databases":
		connID := strArg("connId")
		if connID == "" {
			return nil, errors.New("connId is required")
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		return b.host.sqlMgr.ListDatabases(ctx, conn, pw)
	case "db_list_objects":
		connID := strArg("connId")
		if connID == "" {
			return nil, errors.New("connId is required")
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		objs, err := b.host.sqlMgr.ListObjects(ctx, conn, pw, strArg("database"), strArg("schema"))
		if err != nil {
			return nil, err
		}
		truncated := len(objs) > maxDaemonMCPDBObjects
		if truncated {
			objs = objs[:maxDaemonMCPDBObjects]
		}
		return map[string]any{"objects": objs, "count": len(objs), "truncated": truncated}, nil
	case "db_table_schema":
		connID := strArg("connId")
		table := strArg("table")
		if connID == "" || table == "" {
			return nil, errors.New("connId and table are required")
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		schema, err := b.host.sqlMgr.GetTableFullSchema(ctx, conn, pw, strArg("database"), table)
		if err != nil {
			return nil, err
		}
		if len(schema.Triggers) > maxDaemonMCPDBTriggers {
			schema.Triggers = schema.Triggers[:maxDaemonMCPDBTriggers]
		}
		return schema, nil
	case "db_query":
		connID := strArg("connId")
		sqlText := strArg("sql")
		if connID == "" || sqlText == "" {
			return nil, errors.New("connId and sql are required")
		}
		if err := db.ValidateQuery(sqlText, true, true); err != nil {
			return nil, fmt.Errorf("MCP read-only policy rejected query: %w", err)
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		return b.host.sqlMgr.RunQuery("mcp", conn, pw, sqlText, true, intArg("limit", 50, 200), 0)
	case "db_write_query":
		connID := strArg("connId")
		sqlText := strArg("sql")
		if connID == "" || sqlText == "" {
			return nil, errors.New("connId and sql are required")
		}
		if err := db.ValidateQuery(sqlText, false, true); err != nil {
			return nil, fmt.Errorf("MCP Safe Mode rejected query: %w", err)
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		if conn.ReadOnly {
			return nil, fmt.Errorf("connection %q is marked read-only", conn.Label)
		}
		if db.IsProdEnv(conn.Env) && !boolArg("confirmProd") {
			return nil, fmt.Errorf("mutating MCP operation on production connection %q requires confirmProd=true", conn.Label)
		}
		return b.host.sqlMgr.RunQuery("mcp-write", conn, pw, sqlText, true, intArg("limit", 50, 200), 0)
	case "db_explain":
		connID := strArg("connId")
		sqlText := strArg("sql")
		if connID == "" || sqlText == "" {
			return nil, errors.New("connId and sql are required")
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		return b.host.sqlMgr.ExplainQueryPlan(ctx, conn, pw, sqlText, boolArg("analyze"), boolArg("confirmProd"))
	case "db_diff_schema":
		srcID := strArg("sourceConnId")
		tgtID := strArg("targetConnId")
		if srcID == "" || tgtID == "" {
			return nil, errors.New("sourceConnId and targetConnId are required")
		}
		srcConn, srcPw, err := b.loadDBConn(srcID)
		if err != nil {
			return nil, err
		}
		tgtConn, tgtPw, err := b.loadDBConn(tgtID)
		if err != nil {
			return nil, err
		}
		srcMap, err := b.host.sqlMgr.LoadSchemaMap(srcConn, srcPw)
		if err != nil {
			return nil, err
		}
		tgtMap, err := b.host.sqlMgr.LoadSchemaMap(tgtConn, tgtPw)
		if err != nil {
			return nil, err
		}
		return db.CompareSchemasForEngine(srcMap, tgtMap, srcConn.Engine), nil
	case "git_worktree_list":
		if b.host.db == nil {
			return nil, errors.New("metadata database unavailable")
		}
		siteFilter := strArg("site")
		stacks, err := b.host.db.ListWorktreeStacks(siteFilter)
		if err != nil {
			return nil, err
		}
		gitWTs := make([]gitlocal.WorktreeInfo, 0)
		if siteFilter != "" {
			cfg := b.loadConfig()
			for _, s := range vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, b.host.paths.CertsDir) {
				if (strings.EqualFold(s.Domain, siteFilter) || strings.EqualFold(s.Name, siteFilter)) && s.Path != "" {
					wtCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					if list, lerr := gitlocal.ListWorktrees(wtCtx, s.Path); lerr == nil {
						gitWTs = list
					}
					cancel()
					break
				}
			}
		}
		return map[string]any{"stacks": stacks, "gitWorktrees": gitWTs}, nil
	case "doctor", "redis_cmd", "redis_write_cmd", "mailpit_list", "workspace_up",
		"topology_get", "remote_services_status", "proxy_recent_requests",
		"worktree_provision", "worktree_teardown", "http_run_collection":
		return nil, fmt.Errorf("tool %q requires the dev0 desktop runtime or --in-process mode", name)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (b *dev0dMCPBackend) ListResources() []daemon.MCPResourceSpec {
	src := mcpcore.AllResources()
	out := make([]daemon.MCPResourceSpec, len(src))
	for i, r := range src {
		out[i] = daemon.MCPResourceSpec{
			URI:         r.URI,
			Name:        r.Name,
			Description: r.Description,
			MimeType:    r.MimeType,
		}
	}
	return out
}

func (b *dev0dMCPBackend) ReadResource(ctx context.Context, uri string) (any, error) {
	switch uri {
	case "dev0://sites":
		return b.CallTool(ctx, "sites_list", nil)
	case "dev0://services":
		return b.CallTool(ctx, "services_status", nil)
	case "dev0://logs/recent":
		return b.CallTool(ctx, "logs_tail", map[string]any{"limit": float64(100)})
	case "dev0://topology", "dev0://workspace/active":
		return nil, fmt.Errorf("resource %q requires the dev0 desktop runtime or --in-process mode", uri)
	}
	if domain, ok := mcpcore.ParseSiteEnvResourceURI(uri); ok {
		cfg := b.loadConfig()
		for _, s := range vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, b.host.paths.CertsDir) {
			if strings.EqualFold(s.Domain, domain) {
				raw, err := vhosts.ReadEnv(s.Path)
				if err != nil {
					return nil, fmt.Errorf("read site .env: %w", err)
				}
				return redactEnvSnapshot(raw, s.Domain), nil
			}
		}
		return nil, fmt.Errorf("site %q not found", domain)
	}
	return nil, fmt.Errorf("resource not found: %s", uri)
}

func redactEnvSnapshot(content, domain string) map[string]any {
	env := make(map[string]string)
	redactedCount := 0
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimPrefix(strings.TrimSpace(line), "export ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		val := strings.TrimSpace(v)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		upper := strings.ToUpper(key)
		sensitive := strings.HasSuffix(upper, "_KEY") || upper == "KEY"
		for _, needle := range []string{"SECRET", "PASSWORD", "PASSWD", "PASS", "PWD", "TOKEN", "API_KEY", "APIKEY", "APP_KEY", "PRIVATE", "AUTH", "CREDENTIAL", "DSN", "SIGNING", "SALT", "SESSION", "COOKIE", "CSRF", "CERT", "WEBHOOK", "BEARER", "OAUTH", "ENCRYPTION"} {
			if strings.Contains(upper, needle) {
				sensitive = true
				break
			}
		}
		if sensitive {
			env[key] = "[REDACTED]"
			redactedCount++
			continue
		}
		sc := store.Redact(val)
		if sc != val {
			redactedCount++
		}
		env[key] = sc
	}
	return map[string]any{
		"domain":        domain,
		"exists":        content != "",
		"env":           env,
		"redactedCount": redactedCount,
	}
}

func (b *dev0dMCPBackend) ListPrompts() []daemon.MCPPromptSpec {
	src := mcpcore.AllPrompts()
	out := make([]daemon.MCPPromptSpec, len(src))
	for i, p := range src {
		args := make([]daemon.MCPPromptArg, len(p.Arguments))
		for j, a := range p.Arguments {
			args[j] = daemon.MCPPromptArg{
				Name:        a.Name,
				Description: a.Description,
				Required:    a.Required,
			}
		}
		out[i] = daemon.MCPPromptSpec{
			Name:        p.Name,
			Description: p.Description,
			Arguments:   args,
		}
	}
	return out
}

func (b *dev0dMCPBackend) GetPrompt(name string, args map[string]string) (map[string]any, error) {
	return mcpcore.RenderPrompt(name, args, store.Redact)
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
	for _, key := range []string{"connId", "sourceConnId", "targetConnId", "dbConnId"} {
		if connID, ok := args[key].(string); ok && strings.TrimSpace(connID) != "" {
			if b.host == nil || b.host.db == nil {
				return true
			}
			conn, found, err := b.host.db.GetDBConnection(strings.TrimSpace(connID))
			if err != nil {
				return true
			}
			if found && db.IsProdEnv(conn.Env) {
				return true
			}
		}
	}
	return false
}

func (b *dev0dMCPBackend) Audit(tool, mode, status, summary string) {
	if b.logFn != nil {
		b.logFn("mcp", "info", fmt.Sprintf("tool=%s mode=%s status=%s %s", store.Redact(tool), mode, status, store.Redact(summary)))
	}
}
