package app

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

func TestMCPPolicySessionRulesNonProdAndFailClosedGuards(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)
	shell := &ShellAPI{a: a}

	sqlitePath := filepath.Join(t.TempDir(), "policy.db")
	dbHandle, err := store.Open(sqlitePath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = dbHandle.SQL().Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT)`)
	_ = dbHandle.Close()

	_ = a.db.SaveDBConnection(store.DBConnection{ID: "dev_db", Label: "Dev DB", Engine: "sqlite", FilePath: sqlitePath, Env: "local"})
	_ = a.db.SaveDBConnection(store.DBConnection{ID: "prod_db", Label: "Prod DB", Engine: "sqlite", FilePath: sqlitePath, Env: "production"})

	// Reject invalid scope and wildcard tools.
	if _, err := shell.SetMCPToolSessionRule("*", MCPPolicyAllowSession); err == nil {
		t.Fatal("expected wildcard rule rejected")
	}
	if _, err := shell.SetMCPToolSessionRule("db_write_query", "forever"); err == nil {
		t.Fatal("expected invalid scope rejected")
	}

	// Headless mode (no GUI approver): session rule MUST NEVER bypass ErrMCPNoGUIApprover.
	a.SetMCPApproverConnected(false)
	if _, err := shell.SetMCPToolSessionRule("db_write_query", MCPPolicyAllowSession); err != nil {
		t.Fatalf("SetMCPToolSessionRule: %v", err)
	}
	err = a.requestMCPWriteApprovalErr("db_write_query", json.RawMessage(`{"connId":"dev_db","sql":"INSERT INTO items(name) VALUES ('a')"}`))
	if !errors.Is(err, ErrMCPNoGUIApprover) {
		t.Fatalf("expected ErrMCPNoGUIApprover even with session rule when headless, got %v", err)
	}

	// With GUI approver connected, non-prod allow-once fires once and is consumed.
	a.SetMCPApproverConnected(true)
	rule, err := shell.SetMCPToolSessionRule("db_write_query", MCPPolicyAllowOnce)
	if err != nil || !rule.NonProdOnly || rule.UsesRemaining != 1 {
		t.Fatalf("unexpected allow-once rule: %+v err=%v", rule, err)
	}
	if err := a.requestMCPWriteApprovalErr("db_write_query", json.RawMessage(`{"connId":"dev_db","sql":"INSERT INTO items(name) VALUES ('ok')"}`)); err != nil {
		t.Fatalf("expected non-prod allow-once to approve: %v", err)
	}
	if rules := shell.ListMCPToolSessionRules(); len(rules) != 0 {
		t.Fatalf("expected allow-once rule consumed, got %+v", rules)
	}

	// Prod target MUST NEVER match session rule (even allow-for-session).
	if _, err := shell.SetMCPToolSessionRule("db_write_query", MCPPolicyAllowSession); err != nil {
		t.Fatalf("SetMCPToolSessionRule session: %v", err)
	}
	if a.tryConsumeMCPSessionRule("db_write_query", json.RawMessage(`{"connId":"prod_db","sql":"INSERT INTO items(name) VALUES ('p')"}`)) {
		t.Fatal("session rule must NEVER match production DB connection")
	}
	if a.tryConsumeMCPSessionRule("db_write_query", json.RawMessage(`{"connId":"dev_db","confirmProd":true}`)) {
		t.Fatal("session rule must NEVER match confirmProd=true call")
	}
	if a.tryConsumeMCPSessionRule("worktree_provision", json.RawMessage(`{"env":"production"}`)) {
		t.Fatal("session rule must NEVER match env=production call")
	}
	if !a.tryConsumeMCPSessionRule("db_write_query", json.RawMessage(`{"connId":"dev_db","sql":"INSERT INTO items(name) VALUES ('ok2')"}`)) {
		t.Fatal("expected allow-for-session to match non-prod call")
	}

	// Clear rules.
	shell.ClearMCPToolSessionRules("db_write_query")
	if rules := shell.ListMCPToolSessionRules(); len(rules) != 0 {
		t.Fatalf("expected rules cleared, got %+v", rules)
	}
}

func TestMCPSessionRuleTTLExpiryAndPendingExpiresAt(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)
	shell := &ShellAPI{a: a}
	a.SetMCPApproverConnected(true)

	// Set a session rule with TTL and verify ExpiresAt + TTLMinutes populated.
	rule, err := shell.SetMCPToolSessionRuleWithTTL("db_write_query", MCPPolicyAllowSession, 15)
	if err != nil {
		t.Fatalf("SetMCPToolSessionRuleWithTTL: %v", err)
	}
	if rule.TTLMinutes != 15 || rule.ExpiresAt == "" {
		t.Fatalf("expected TTLMinutes=15 and non-empty ExpiresAt, got %+v", rule)
	}
	if _, err := time.Parse(time.RFC3339, rule.ExpiresAt); err != nil {
		t.Fatalf("invalid rule.ExpiresAt: %v", err)
	}

	// Expire the rule and verify it is rejected & pruned on consume/list.
	h := a.mcpHub()
	h.mu.Lock()
	h.sessionRules["db_write_query"].ExpiresAt = time.Now().UTC().Add(-1 * time.Minute).Format(time.RFC3339)
	h.mu.Unlock()
	if a.tryConsumeMCPSessionRule("db_write_query", json.RawMessage(`{"sql":"INSERT INTO x VALUES (1)"}`)) {
		t.Fatal("expired session rule must never approve a call")
	}
	if rules := shell.ListMCPToolSessionRules(); len(rules) != 0 {
		t.Fatalf("expected expired rule pruned, got %+v", rules)
	}

	// Verify pending approval payload carries server-supplied expiresAt and isProd.
	h.mu.Lock()
	h.writeTimeout = 120 * time.Millisecond
	h.mu.Unlock()
	done := make(chan bool, 1)
	go func() {
		done <- a.requestMCPWriteApproval("service_restart", json.RawMessage(`{"serviceId":"prod-api"}`))
	}()
	deadline := time.Now().Add(2 * time.Second)
	var pw MCPPendingWrite
	for time.Now().Before(deadline) {
		if list := shell.ListPendingMCPWrites(); len(list) == 1 {
			pw = list[0]
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if pw.ID == "" || pw.ExpiresAt == "" || !pw.IsProd {
		t.Fatalf("expected pending write with server expiresAt and isProd=true, got %+v", pw)
	}
	_ = shell.ResolveMCPWrite(pw.ID, false)
	<-done
}

func TestQueryMCPAuditLogFilterPaginateAndRedact(t *testing.T) {
	a, _ := newTestApp(t)
	shell := &ShellAPI{a: a}
	h := a.mcpHub()
	h.mu.Lock()
	h.token = "live-secret-tok-777"
	h.mu.Unlock()

	a.recordMCPAudit("db_query", MCPModeReadOnly, "ok", "select users token=live-secret-tok-777")
	a.recordMCPAudit("db_write_query", MCPModeInteractiveWrite, "denied", "password=hunter2blocked")
	a.recordMCPAudit("db_write_query", MCPModeInteractiveWrite, "approved", "insert item ok")
	a.recordMCPAudit("db_write_query", MCPModeInteractiveWrite, "approved", "update item ok")

	page, err := shell.QueryMCPAuditLog(MCPAuditQuery{
		Tool:   "db_write_query",
		Status: "approved",
		Limit:  1,
		Offset: 0,
	})
	if err != nil {
		t.Fatalf("QueryMCPAuditLog: %v", err)
	}
	if page.Total != 2 || len(page.Entries) != 1 || !page.HasMore {
		t.Fatalf("unexpected page: %+v", page)
	}
	if !strings.Contains(page.Entries[0].Summary, "update item") {
		t.Fatalf("expected newest entry first, got %+v", page.Entries[0])
	}

	allPage, err := shell.QueryMCPAuditLog(MCPAuditQuery{Query: "users"})
	if err != nil {
		t.Fatalf("QueryMCPAuditLog search: %v", err)
	}
	if len(allPage.Entries) != 1 {
		t.Fatalf("expected 1 match for users, got %+v", allPage)
	}
	if strings.Contains(allPage.Entries[0].Summary, "live-secret-tok-777") {
		t.Fatalf("audit query leaked bearer token: %+v", allPage.Entries[0])
	}

	deniedPage, err := shell.QueryMCPAuditLog(MCPAuditQuery{Status: "denied"})
	if err != nil {
		t.Fatalf("QueryMCPAuditLog denied: %v", err)
	}
	if len(deniedPage.Entries) != 1 || strings.Contains(deniedPage.Entries[0].Summary, "hunter2blocked") {
		t.Fatalf("audit query leaked password or missed entry: %+v", deniedPage)
	}
}

func TestExportMCPAuditLogRedactedJSONAndCSV(t *testing.T) {
	a, _ := newTestApp(t)
	shell := &ShellAPI{a: a}
	h := a.mcpHub()
	h.mu.Lock()
	h.token = "live-hub-bearer-token-xyz"
	h.mu.Unlock()

	a.recordMCPAudit("proxy_recent_requests", MCPModeReadOnly, "ok", "=CMD('calc') password=topsecretpassword token=live-hub-bearer-token-xyz")

	jsonOut, err := shell.ExportMCPAuditLog("json")
	if err != nil {
		t.Fatalf("ExportMCPAuditLog json: %v", err)
	}
	if strings.Contains(jsonOut, "topsecretpassword") || strings.Contains(jsonOut, "live-hub-bearer-token-xyz") {
		t.Fatalf("JSON export leaked secret: %s", jsonOut)
	}
	var parsed []MCPAuditEntry
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("invalid JSON export: %v", err)
	}
	if len(parsed) == 0 || !strings.Contains(parsed[0].Summary, "[REDACTED]") {
		t.Fatalf("unexpected JSON audit export: %+v", parsed)
	}

	csvOut, err := shell.ExportMCPAuditLog("csv")
	if err != nil {
		t.Fatalf("ExportMCPAuditLog csv: %v", err)
	}
	if strings.Contains(csvOut, "topsecretpassword") || strings.Contains(csvOut, "live-hub-bearer-token-xyz") {
		t.Fatalf("CSV export leaked secret: %s", csvOut)
	}
	rows, err := csv.NewReader(strings.NewReader(csvOut)).ReadAll()
	if err != nil || len(rows) < 2 {
		t.Fatalf("invalid CSV export: rows=%v err=%v", rows, err)
	}
	if rows[0][0] != "id" || !strings.HasPrefix(rows[1][5], "'=CMD") {
		t.Fatalf("expected CSV header and neutralized formula cell, got %+v", rows)
	}

	if _, err := shell.ExportMCPAuditLog("xml"); err == nil {
		t.Fatal("expected unsupported export format rejected")
	}
}

func TestIsMCPArgsTargetingProdExpanded(t *testing.T) {
	a, base := newTestApp(t)

	// Shared db.IsProdEnv coverage via isMCPProdEnv.
	for _, env := range []string{"prod", "production", "prod-us", "prod_main", "production-eu"} {
		if !isMCPProdEnv(env) {
			t.Errorf("expected isMCPProdEnv(%q) == true", env)
		}
	}
	for _, env := range []string{"", "local", "staging", "product"} {
		if isMCPProdEnv(env) {
			t.Errorf("expected isMCPProdEnv(%q) == false", env)
		}
	}

	// Register a prod SQLite DB connection for parent .env matching.
	prodSQLite := filepath.Join(t.TempDir(), "prod.sqlite")
	if err := a.db.SaveDBConnection(store.DBConnection{ID: "p_db", Label: "Prod SQLite", Engine: "sqlite", FilePath: prodSQLite, Env: "prod-eu"}); err != nil {
		t.Fatal(err)
	}
	if err := a.db.SaveDBConnection(store.DBConnection{ID: "l_db", Label: "Local SQLite", Engine: "sqlite", FilePath: filepath.Join(t.TempDir(), "dev.sqlite"), Env: "local"}); err != nil {
		t.Fatal(err)
	}

	// service_restart
	if !a.isMCPArgsTargetingProd("service_restart", json.RawMessage(`{"serviceId":"prod-worker"}`)) {
		t.Error("expected service_restart prod-worker to target prod")
	}
	if !a.isMCPArgsTargetingProd("service_restart", json.RawMessage(`{"serviceId":"api_production"}`)) {
		t.Error("expected service_restart api_production to target prod")
	}
	if a.isMCPArgsTargetingProd("service_restart", json.RawMessage(`{"serviceId":"product-api"}`)) {
		t.Error("did not expect service_restart product-api to target prod")
	}

	// workspace_up (.env prod env)
	wsProdEnv := filepath.Join(base, "www", "ws-prod")
	if err := os.MkdirAll(wsProdEnv, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsProdEnv, ".env"), []byte("APP_ENV=prod-us\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsArg, _ := json.Marshal(map[string]any{"path": wsProdEnv})
	if !a.isMCPArgsTargetingProd("workspace_up", wsArg) {
		t.Error("expected workspace_up with APP_ENV=prod-us to target prod")
	}

	// workspace_up (non-prod .env)
	wsLocal := filepath.Join(base, "www", "ws-local")
	if err := os.MkdirAll(wsLocal, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsLocal, ".env"), []byte("APP_ENV=local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wsLocalArg, _ := json.Marshal(map[string]any{"path": wsLocal})
	if a.isMCPArgsTargetingProd("workspace_up", wsLocalArg) {
		t.Error("did not expect workspace_up with APP_ENV=local to target prod")
	}

	// workspace_up (activeOverlay pointing to prod overlay DB)
	wsOverlay := filepath.Join(base, "www", "ws-ov")
	if err := os.MkdirAll(wsOverlay, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsOverlay, ".dev0.json"), []byte(`{"schemaVersion":7,"name":"ov-app","overlays":{"live":{"env":"staging","dbConnId":"p_db"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := a.getConfig()
	cfg.ActiveOverlay = "live"
	a.setConfig(cfg)
	wsOvArg, _ := json.Marshal(map[string]any{"path": wsOverlay})
	if !a.isMCPArgsTargetingProd("workspace_up", wsOvArg) {
		t.Error("expected workspace_up with activeOverlay -> p_db to target prod")
	}
	cfg.ActiveOverlay = ""
	a.setConfig(cfg)

	// worktree_provision (parent .env references prod SQLite DB)
	wtSiteDir := filepath.Join(base, "www", "wt-parent")
	if err := os.MkdirAll(wtSiteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSiteDir, "index.php"), []byte("<?php echo 1;"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wtSiteDir, ".env"), []byte("APP_ENV=local\nDB_CONNECTION=sqlite\nDB_DATABASE="+prodSQLite+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !a.isMCPArgsTargetingProd("worktree_provision", json.RawMessage(`{"site":"wt-parent.test","branch":"feat/x"}`)) {
		t.Error("expected worktree_provision with parent .env referencing prod SQLite DB to target prod")
	}

	// plugin:<id>:<tool> nested args
	if !a.isMCPArgsTargetingProd("plugin:acme:deploy", json.RawMessage(`{"config":{"target_env":"prod-us"}}`)) {
		t.Error("expected plugin tool with nested target_env=prod-us to target prod")
	}
	if !a.isMCPArgsTargetingProd("plugin:acme:migrate", json.RawMessage(`{"targets":[{"connectionId":"p_db"}]}`)) {
		t.Error("expected plugin tool with nested connectionId=p_db to target prod")
	}
	if a.isMCPArgsTargetingProd("plugin:acme:deploy", json.RawMessage(`{"config":{"target_env":"staging","connectionId":"l_db"}}`)) {
		t.Error("did not expect plugin tool with staging/l_db args to target prod")
	}
}

func TestMCPPolicyConfigEnforcedRedisGuardAndV7Manifest(t *testing.T) {
	a, base := newTestApp(t)
	initCfg := a.getConfig()
	initCfg.Daemon.OwnMCP = false
	a.setConfig(initCfg)
	shell := &ShellAPI{a: a}
	a.SetMCPApproverConnected(true)

	// 1. AllowNonProdSessionRules=false disables registering and consuming session rules.
	if _, err := shell.SetMCPToolSessionRule("db_write_query", MCPPolicyAllowSession); err != nil {
		t.Fatalf("expected rule creation while policy allows it: %v", err)
	}
	cfg := a.getConfig()
	cfg.MCP.Policy.AllowNonProdSessionRules = false
	cfg.MCP.Policy.AuditExportMaxRows = 2
	a.setConfig(cfg)
	if a.tryConsumeMCPSessionRule("db_write_query", json.RawMessage(`{"sql":"INSERT INTO x VALUES (1)"}`)) {
		t.Fatal("expected AllowNonProdSessionRules=false to block consuming existing rule")
	}
	if _, err := shell.SetMCPToolSessionRule("db_write_query", MCPPolicyAllowOnce); err == nil {
		t.Fatal("expected AllowNonProdSessionRules=false to reject new rule")
	}

	// 2. AuditExportMaxRows caps exported JSON and CSV entries.
	a.recordMCPAudit("doctor", MCPModeReadOnly, "ok", "row-1")
	a.recordMCPAudit("doctor", MCPModeReadOnly, "ok", "row-2")
	a.recordMCPAudit("doctor", MCPModeReadOnly, "ok", "row-3")
	a.recordMCPAudit("doctor", MCPModeReadOnly, "ok", "row-4")
	jsonOut, err := shell.ExportMCPAuditLog("json")
	if err != nil {
		t.Fatalf("ExportMCPAuditLog json: %v", err)
	}
	var parsed []MCPAuditEntry
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("unmarshal json export: %v", err)
	}
	if len(parsed) != 2 {
		t.Fatalf("expected AuditExportMaxRows=2 to cap JSON export, got %d", len(parsed))
	}
	csvOut, err := shell.ExportMCPAuditLog("csv")
	if err != nil {
		t.Fatalf("ExportMCPAuditLog csv: %v", err)
	}
	rows, err := csv.NewReader(strings.NewReader(csvOut)).ReadAll()
	if err != nil || len(rows) != 3 { // header + 2 rows
		t.Fatalf("expected header + 2 CSV rows, got rows=%v err=%v", rows, err)
	}

	// 3. Standalone Redis connections are checked in checkMCPConnWriteGuard and isDBConnIDTargetingProd.
	_ = a.db.SaveRedisConnection(store.RedisConnection{ID: "r_ro", Label: "RO Redis", Host: "127.0.0.1", Port: 6379, Env: "local", ReadOnly: true})
	_ = a.db.SaveRedisConnection(store.RedisConnection{ID: "r_prod", Label: "Prod Redis", Host: "127.0.0.1", Port: 6380, Env: "production", ReadOnly: false})
	if err := a.checkMCPConnWriteGuard("r_ro", true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("expected read-only Redis guard error, got %v", err)
	}
	if err := a.checkMCPConnWriteGuard("r_prod", false); err == nil || !strings.Contains(err.Error(), "confirmProd=true") {
		t.Fatalf("expected prod Redis guard error without confirmProd, got %v", err)
	}
	if err := a.checkMCPConnWriteGuard("r_prod", true); err != nil {
		t.Fatalf("expected confirmed prod Redis write allowed, got %v", err)
	}
	if !a.isDBConnIDTargetingProd("r_prod") {
		t.Fatal("expected isDBConnIDTargetingProd(r_prod) == true")
	}
	if a.isDBConnIDTargetingProd("r_ro") {
		t.Fatal("expected isDBConnIDTargetingProd(r_ro) == false")
	}

	// 4. isWorkspacePathTargetingProd loads schemaVersion 7 manifests.
	wsV7 := filepath.Join(base, "www", "ws-v7")
	if err := os.MkdirAll(wsV7, 0o755); err != nil {
		t.Fatal(err)
	}
	v7JSON := `{"schemaVersion":7,"name":"v7-app","worktree":{"redisPrefix":"wt:"},"overlays":{"prodlike":{"env":"staging","dbConnId":"r_prod"}}}`
	if err := os.WriteFile(filepath.Join(wsV7, ".dev0.json"), []byte(v7JSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.ActiveOverlay = "prodlike"
	a.setConfig(cfg)
	if !a.isWorkspacePathTargetingProd(wsV7) {
		t.Fatal("expected v7 workspace manifest overlay referencing prod Redis conn to target prod")
	}

	// 5. v9 workspace manifest with per-workspace activeOverlay="prod" triggers prod guard even when global ActiveOverlay is empty.
	wsV9 := filepath.Join(base, "www", "ws-v9")
	if err := os.MkdirAll(wsV9, 0o755); err != nil {
		t.Fatal(err)
	}
	v9JSON := `{"schemaVersion":9,"name":"v9-app","activeOverlay":"prod","overlays":{"prod":{"env":"production"}}}`
	if err := os.WriteFile(filepath.Join(wsV9, ".dev0.json"), []byte(v9JSON), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.ActiveOverlay = ""
	a.setConfig(cfg)
	if !a.isWorkspacePathTargetingProd(wsV9) {
		t.Fatal("expected v9 workspace manifest activeOverlay=prod to target prod")
	}
}

func TestMCPDaemonIPCBridgeNotifyRulesAndAudit(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "10.1.0-test", Endpoint: ep})
	var notified []string
	var rules []MCPToolSessionRule
	auditEntries := []MCPAuditEntry{
		{ID: "aud-1", Time: time.Now().UTC().Format(time.RFC3339), Tool: "db_query", Mode: MCPModeReadOnly, Status: "ok", Summary: "daemon row"},
	}
	_ = srv.Register("mcp.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return daemon.MCPDaemonStatus{Owned: true, Running: true, URL: "http://127.0.0.1:1/mcp", Mode: MCPModeReadOnly}, nil
	})
	_ = srv.Register("mcp.notify", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		notified = append(notified, req.Method+":"+string(req.Params))
		return map[string]any{"method": req.Method, "delivered": 2}, nil
	})
	_ = srv.Register("mcp.audit.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]any{"entries": auditEntries, "total": len(auditEntries)}, nil
	})
	_ = srv.Register("mcp.policy.rule.set", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Tool       string `json:"tool"`
			Scope      string `json:"scope"`
			TTLMinutes int    `json:"ttlMinutes"`
		}
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		r := MCPToolSessionRule{Tool: req.Tool, Scope: req.Scope, NonProdOnly: true, TTLMinutes: req.TTLMinutes, UsesRemaining: 1}
		rules = []MCPToolSessionRule{r}
		return r, nil
	})
	_ = srv.Register("mcp.policy.rule.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return rules, nil
	})
	_ = srv.Register("mcp.policy.rule.clear", func(_ context.Context, _ json.RawMessage) (any, error) {
		rules = nil
		return map[string]any{"cleared": true}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnMCP = true
	cfg.MCP.Enabled = true
	cfg.MCP.Policy.AllowNonProdSessionRules = true
	a.setConfig(cfg)
	a.mcpHub().daemonEndpoint = ep

	if n := a.NotifyMCPToolsListChanged(); n != 2 {
		t.Fatalf("expected 2 delivered from daemon mcp.notify tools/list_changed, got %d", n)
	}
	if n := a.NotifyMCPResourcesUpdated("dev0://sites"); n != 2 {
		t.Fatalf("expected 2 delivered from daemon mcp.notify resources/updated, got %d", n)
	}
	if len(notified) != 2 || !strings.Contains(notified[0], MCPNotifyToolsListChanged) || !strings.Contains(notified[1], "dev0://sites") {
		t.Fatalf("unexpected bridged notifications: %v", notified)
	}

	if got := a.GetMCPHubStatus(); got.AuditCount != 1 {
		t.Fatalf("expected GetMCPHubStatus AuditCount=1 from daemon, got %+v", got)
	}
	if got := a.ListMCPAuditLog(); len(got) != 1 || got[0].ID != "aud-1" {
		t.Fatalf("expected ListMCPAuditLog bridged from daemon, got %+v", got)
	}

	r, err := a.SetMCPToolSessionRuleWithTTL("db_write_query", MCPPolicyAllowOnce, 10)
	if err != nil || r.Tool != "db_write_query" || r.TTLMinutes != 10 {
		t.Fatalf("SetMCPToolSessionRuleWithTTL bridge failed: r=%+v err=%v", r, err)
	}
	if got := a.ListMCPToolSessionRules(); len(got) != 1 || got[0].Tool != "db_write_query" {
		t.Fatalf("ListMCPToolSessionRules bridge failed: %+v", got)
	}
	a.ClearMCPToolSessionRules("db_write_query")
	if got := a.ListMCPToolSessionRules(); len(got) != 0 {
		t.Fatalf("expected daemon session rules cleared, got %+v", got)
	}
}
