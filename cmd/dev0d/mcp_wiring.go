package main

import (
	"bytes"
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

var daemonSupportedTools = map[string]bool{
	"doctor":                 true,
	"services_status":        true,
	"sites_list":             true,
	"logs_tail":              true,
	"service_restart":        true,
	"mailpit_list":           true,
	"workspace_up":           true,
	"db_list_databases":      true,
	"db_list_objects":        true,
	"db_table_schema":        true,
	"db_query":               true,
	"db_write_query":         true,
	"db_explain":             true,
	"db_diff_schema":         true,
	"topology_get":           true,
	"git_worktree_list":      true,
	"proxy_recent_requests":  true,
	"worktree_provision":     true,
	"worktree_teardown":      true,
	"http_run_collection":    true,
	"redis_cmd":              true,
	"redis_write_cmd":        true,
	"remote_services_status": true,
}

var daemonSupportedResources = map[string]bool{
	"dev0://sites":             true,
	"dev0://services":          true,
	"dev0://logs/recent":       true,
	"dev0://topology":          true,
	"dev0://workspace/active":  true,
	"dev0://site/{domain}/env": true,
}

// DaemonMCPWiring holds the Wails-free daemon-hosted MCP Hub v3/v4 controller and shutdown hook.
// Callers in cmd/dev0d/main.go pass Handler into daemon.IPCv7Deps{MCP: wiring.Handler}
// and defer wiring.Close().
type DaemonMCPWiring struct {
	Handler daemon.MCPDaemonHandler
	Hub     *daemon.MCPHubV3
	Close   func() error

	tokenMu sync.RWMutex
	token   string
	audit   *daemonMCPAuditStore
	rules   *daemonMCPSessionRuleStore
	loadCfg func() config.Config
}

// TryConsumeSessionRule checks and consumes an active non-prod session rule only when a GUI
// approver is connected and the call does not target a production environment.
func (w *DaemonMCPWiring) TryConsumeSessionRule(tool string, rawArgs json.RawMessage, isProd bool) bool {
	if w == nil || w.Hub == nil || w.rules == nil || !w.Hub.HasApprover() || isProd {
		return false
	}
	if w.loadCfg != nil && !w.loadCfg().MCP.Policy.AllowNonProdSessionRules {
		return false
	}
	scope, ok := w.rules.tryConsume(tool)
	if !ok {
		return false
	}
	if w.audit != nil {
		w.audit.record(tool, daemon.MCPModeInteractiveWrite, "approved", fmt.Sprintf("allowed by non-prod %s session rule", scope))
	}
	return true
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
	audit := &daemonMCPAuditStore{srv: srv}
	rules := &daemonMCPSessionRuleStore{}
	loadCfg := func() config.Config {
		return config.Config{MCP: config.MCPConfig{Policy: config.MCPPolicyConfig{AllowNonProdSessionRules: true}}}
	}
	if dbBackend, ok := backend.(*dev0dMCPBackend); ok {
		audit.db = dbBackend.hostDB()
		dbBackend.auditStore = audit
		loadCfg = dbBackend.loadConfig
	}
	w := &DaemonMCPWiring{
		Handler: hub,
		Hub:     hub,
		audit:   audit,
		rules:   rules,
		loadCfg: loadCfg,
	}
	if dbBackend, ok := backend.(*dev0dMCPBackend); ok {
		dbBackend.tryConsumeRule = w.TryConsumeSessionRule
	}
	audit.tokenFn = w.Token
	w.Close = func() error {
		rules.clear("")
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
		audit.record("mcp_hub", st.Mode, "started", "listening at "+st.URL)
		return map[string]any{"status": st, "token": token}, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.hub.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		prev := hub.Status()
		if err := hub.Stop(); err != nil {
			return nil, err
		}
		rules.clear("")
		w.setToken("")
		if prev.Running {
			audit.record("mcp_hub", prev.Mode, "stopped", "daemon MCP hub stopped")
		}
		return hub.Status(), nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.hub.token", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"status": hub.Status(), "token": hub.Token()}, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.audit.list", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Limit  int `json:"limit,omitempty"`
			Offset int `json:"offset,omitempty"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, errors.New("invalid mcp.audit.list params")
			}
		}
		entries, total := audit.list(req.Limit, req.Offset)
		return map[string]any{"entries": entries, "total": total}, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.policy.rule.set", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Tool       string `json:"tool"`
			Scope      string `json:"scope"`
			TTLMinutes int    `json:"ttlMinutes,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid mcp.policy.rule.set params")
		}
		rule, err := rules.set(w.loadCfg(), req.Tool, req.Scope, req.TTLMinutes)
		if err != nil {
			return nil, err
		}
		audit.record("mcp_policy", hub.Status().Mode, "updated", fmt.Sprintf("set non-prod %s rule for %s (ttl %dm)", rule.Scope, rule.Tool, rule.TTLMinutes))
		return rule, nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.policy.rule.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return rules.list(), nil
	}); err != nil {
		return nil, err
	}
	if err := srv.Register("mcp.policy.rule.clear", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Tool string `json:"tool,omitempty"`
		}
		if len(params) > 0 {
			_ = json.Unmarshal(params, &req)
		}
		rules.clear(req.Tool)
		return map[string]any{"cleared": true}, nil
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
	version        string
	host           *daemonRuntimeHost
	logFn          func(source, level, msg string)
	auditStore     *daemonMCPAuditStore
	tryConsumeRule func(tool string, rawArgs json.RawMessage, isProd bool) bool
}

// TryConsumeSessionRule implements daemon.MCPSessionRuleConsumer so dev0d-hosted MCP Hub v3/v4
// auto-approves non-prod session rules when a GUI approver is attached.
func (b *dev0dMCPBackend) TryConsumeSessionRule(tool string, rawArgs json.RawMessage, isProd bool) bool {
	if b == nil || b.tryConsumeRule == nil {
		return false
	}
	return b.tryConsumeRule(tool, rawArgs, isProd)
}

func (b *dev0dMCPBackend) hostDB() *store.DB {
	if b == nil || b.host == nil {
		return nil
	}
	return b.host.db
}

func (b *dev0dMCPBackend) Version() string { return b.version }

func (b *dev0dMCPBackend) ListTools() []daemon.MCPToolSpec {
	src := mcpcore.AllTools()
	out := make([]daemon.MCPToolSpec, 0, len(daemonSupportedTools))
	for _, t := range src {
		if !daemonSupportedTools[t.Name] {
			continue
		}
		out = append(out, daemon.MCPToolSpec{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: t.InputSchema,
			Mutating:    t.Mutating,
		})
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
		if err := db.ValidateQuery(sqlText, true, true); err != nil {
			return nil, fmt.Errorf("MCP read-only policy rejected query: %w", err)
		}
		conn, pw, err := b.loadDBConn(connID)
		if err != nil {
			return nil, err
		}
		analyze := boolArg("analyze")
		confirmProd := boolArg("confirmProd")
		if analyze && db.IsProdEnv(conn.Env) && !confirmProd {
			return nil, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", conn.Label)
		}
		target := db.WithDatabase(conn, strArg("database"))
		explainCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return b.host.sqlMgr.ExplainQueryPlan(explainCtx, target, pw, sqlText, analyze, confirmProd)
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
	case "redis_cmd":
		connID := strArg("connId")
		cmdText := strArg("command")
		if connID == "" || cmdText == "" {
			return nil, errors.New("connId and command are required")
		}
		return b.execRedisTool(connID, cmdText, true, false)
	case "redis_write_cmd":
		connID := strArg("connId")
		cmdText := strArg("command")
		if connID == "" || cmdText == "" {
			return nil, errors.New("connId and command are required")
		}
		return b.execRedisTool(connID, cmdText, false, boolArg("confirmProd"))
	case "remote_services_status":
		return b.readRemoteServicesStatus(strArg("remoteId"))
	case "doctor":
		return b.runDoctorTool()
	case "mailpit_list":
		return b.runMailpitListTool()
	case "workspace_up":
		return b.runWorkspaceUpTool(strArg("path"))
	case "topology_get":
		return b.buildTopology(), nil
	case "proxy_recent_requests":
		return b.runProxyRecentRequestsTool(intArg("limit", 50, daemonMaxMCPProxyRequests)), nil
	case "worktree_provision":
		return b.runWorktreeProvisionTool(ctx, args)
	case "worktree_teardown":
		return b.runWorktreeTeardownTool(ctx, args)
	case "http_run_collection":
		return b.runHTTPCollectionTool(ctx, args)
	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func (b *dev0dMCPBackend) ListResources() []daemon.MCPResourceSpec {
	src := mcpcore.AllResources()
	out := make([]daemon.MCPResourceSpec, 0, len(daemonSupportedResources))
	for _, r := range src {
		if !daemonSupportedResources[r.URI] {
			continue
		}
		out = append(out, daemon.MCPResourceSpec{
			URI:         r.URI,
			Name:        r.Name,
			Description: r.Description,
			MimeType:    r.MimeType,
		})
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
	case "dev0://topology":
		return b.buildTopology(), nil
	case "dev0://workspace/active":
		return b.readActiveWorkspaceResource(), nil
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

func (b *dev0dMCPBackend) IsProdCall(tool string, rawArgs json.RawMessage) bool {
	trimmed := bytes.TrimSpace(rawArgs)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var args map[string]any
	if err := json.Unmarshal(trimmed, &args); err != nil {
		return true
	}
	if v, ok := args["confirmProd"].(bool); ok && v {
		return true
	}
	for k, raw := range args {
		val, ok := raw.(string)
		if !ok {
			continue
		}
		s := strings.TrimSpace(val)
		if s == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "env", "environment", "overlay":
			if db.IsProdEnv(s) {
				return true
			}
		case "serviceid":
			if isProdServiceID(s) {
				return true
			}
		case "connid", "sourceconnid", "targetconnid", "dbconnid", "connectionid":
			if b.isConnIDProd(s) {
				return true
			}
		case "stackid":
			if b.isStackIDProd(s) {
				return true
			}
		case "remoteid":
			if b.isRemoteIDProd(s) {
				return true
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(tool), "service_restart") && b.host != nil && b.host.mgr != nil {
		if sid, ok := args["serviceId"].(string); ok && strings.TrimSpace(sid) != "" {
			cleanSID := strings.TrimSpace(sid)
			for _, st := range b.host.mgr.ListStatuses() {
				if strings.EqualFold(st.ID, cleanSID) && (isProdServiceID(st.ID) || isProdServiceID(st.Name)) {
					return true
				}
			}
		}
	}
	return false
}

func (b *dev0dMCPBackend) Audit(tool, mode, status, summary string) {
	if b.auditStore != nil {
		b.auditStore.record(tool, mode, status, summary)
	}
	if b.logFn != nil {
		b.logFn("mcp", "info", fmt.Sprintf("tool=%s mode=%s status=%s %s", store.Redact(tool), mode, status, store.Redact(summary)))
	}
}
