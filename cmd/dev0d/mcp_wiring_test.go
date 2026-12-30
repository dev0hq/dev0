package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func TestDaemonMCPWiringCatalogAndAutoStart(t *testing.T) {
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.2.0-test"})
	host := &daemonRuntimeHost{}
	cfg := config.Config{MCP: config.MCPConfig{Mode: daemon.MCPModeReadOnly}}

	wiring, err := wireDaemonMCPFromRuntime(srv, true, "9.2.0-test", cfg, host, nil)
	if err != nil {
		t.Fatalf("wireDaemonMCPFromRuntime: %v", err)
	}
	defer func() { _ = wiring.Close() }()

	st := wiring.Hub.Status()
	if !st.Owned || !st.Running || st.URL == "" {
		t.Fatalf("expected MCP Hub auto-started when owned=true, got %+v", st)
	}
	autostartTok := wiring.Token()
	if len(autostartTok) < 32 {
		t.Fatalf("expected non-empty autostart bearer token from wiring.Token(), got len=%d", len(autostartTok))
	}
	if err := daemon.RegisterIPCv9Handlers(srv, daemon.IPCv9Deps{MCP: wiring.Handler}); err != nil {
		t.Fatal(err)
	}
	ep := testSocketEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck
	client := daemon.NewClient(ep, 2*time.Second)
	var tokResp struct {
		Status daemon.MCPDaemonStatus `json:"status"`
		Token  string                 `json:"token"`
	}
	if err := client.Call(ctx, "mcp.hub.token", nil, &tokResp); err != nil {
		t.Fatalf("mcp.hub.token: %v", err)
	}
	if !tokResp.Status.Running || tokResp.Token != autostartTok {
		t.Fatalf("expected mcp.hub.token to return autostart token, got running=%v match=%v", tokResp.Status.Running, tokResp.Token == autostartTok)
	}
	var v5 daemon.MCPHubV5Status
	if err := client.Call(ctx, "mcp.hub.v5.status", nil, &v5); err != nil {
		t.Fatalf("mcp.hub.v5.status: %v", err)
	}
	rawV5, _ := json.Marshal(v5)
	if strings.Contains(string(rawV5), autostartTok) {
		t.Fatal("mcp.hub.v5.status leaked bearer token")
	}
	if err := client.Call(ctx, "mcp.hub.stop", nil, nil); err != nil {
		t.Fatalf("mcp.hub.stop: %v", err)
	}
	if wiring.Token() != "" {
		t.Fatal("expected empty token after mcp.hub.stop")
	}

	b := &dev0dMCPBackend{version: "9.2.0-test", host: host}
	tools := b.ListTools()
	if len(tools) != 23 {
		t.Fatalf("expected all 23 canonical tools in dev0d backend, got %d", len(tools))
	}
	toolNames := make(map[string]bool, len(tools))
	for _, ts := range tools {
		toolNames[ts.Name] = true
	}
	for _, supported := range []string{
		"doctor", "mailpit_list", "workspace_up", "topology_get", "proxy_recent_requests",
		"worktree_provision", "worktree_teardown", "http_run_collection",
		"redis_cmd", "redis_write_cmd", "remote_services_status", "db_explain",
	} {
		if !toolNames[supported] {
			t.Fatalf("dev0d ListTools missing supported tool %q", supported)
		}
	}
	resources := b.ListResources()
	if len(resources) != 6 {
		t.Fatalf("expected all 6 canonical resources in dev0d backend, got %d", len(resources))
	}
	resURIs := make(map[string]bool, len(resources))
	for _, r := range resources {
		resURIs[r.URI] = true
	}
	for _, wantURI := range []string{"dev0://topology", "dev0://workspace/active", "dev0://sites", "dev0://services", "dev0://logs/recent", "dev0://site/{domain}/env"} {
		if !resURIs[wantURI] {
			t.Fatalf("dev0d ListResources missing %q", wantURI)
		}
	}
	if len(b.ListPrompts()) != 5 {
		t.Fatalf("expected 5 canonical prompts in dev0d backend, got %d", len(b.ListPrompts()))
	}
	prompt, err := b.GetPrompt("diagnose_502", map[string]string{"domain": "app.test"})
	if err != nil || prompt["description"] == "" {
		t.Fatalf("expected v6 prompt diagnose_502 rendered, got=%v err=%v", prompt, err)
	}

	// Verify owned=false does NOT auto-start.
	srv2 := daemon.NewServer(daemon.ServerConfig{Version: "9.2.0-test"})
	w2, err := wireDaemonMCPFromRuntime(srv2, false, "9.2.0-test", cfg, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w2.Close() }()
	if w2.Hub.Status().Running {
		t.Fatal("expected owned=false NOT to auto-start MCP Hub")
	}
}

func TestDaemonMCPBackendIsProdCallChecksDBConn(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)

	if err := st.SaveDBConnection(store.DBConnection{ID: "c-prod", Label: "Prod DB", Engine: "sqlite", FilePath: filepath.Join(tmp, "p.db"), Env: "production"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDBConnection(store.DBConnection{ID: "c-dev", Label: "Dev DB", Engine: "sqlite", FilePath: filepath.Join(tmp, "d.db"), Env: "local"}); err != nil {
		t.Fatal(err)
	}

	b := &dev0dMCPBackend{host: &daemonRuntimeHost{db: st, sqlMgr: sqlMgr}}
	if !b.IsProdCall("db_write_query", json.RawMessage(`{"connId":"c-prod","sql":"DELETE FROM t WHERE id=1"}`)) {
		t.Fatal("expected prod DB connId flagged as prod")
	}
	if b.IsProdCall("db_write_query", json.RawMessage(`{"connId":"c-dev","sql":"DELETE FROM t WHERE id=1"}`)) {
		t.Fatal("expected local DB connId not flagged as prod")
	}
	if !b.IsProdCall("db_write_query", json.RawMessage(`{invalid`)) {
		t.Fatal("expected invalid JSON args fail-closed as prod")
	}
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-prod", Label: "Prod Redis", Host: "127.0.0.1", Port: 6379, Env: "production"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-dev", Label: "Dev Redis", Host: "127.0.0.1", Port: 6379, Env: "local"}); err != nil {
		t.Fatal(err)
	}
	if !b.IsProdCall("redis_write_cmd", json.RawMessage(`{"connId":"r-prod","command":"SET a 1"}`)) {
		t.Fatal("expected prod Redis connId flagged as prod")
	}
	if b.IsProdCall("redis_write_cmd", json.RawMessage(`{"connId":"r-dev","command":"SET a 1"}`)) {
		t.Fatal("expected local Redis connId not flagged as prod")
	}
	if !b.IsProdCall("custom_tool", json.RawMessage(`{"connectionId":"r-prod"}`)) {
		t.Fatal("expected connectionId alias checked for prod Redis conn")
	}
	if !b.IsProdCall("service_restart", json.RawMessage(`{"serviceId":"nginx-prod"}`)) {
		t.Fatal("expected isProdServiceID to flag nginx-prod")
	}
	if b.IsProdCall("service_restart", json.RawMessage(`{"serviceId":"nginx-local"}`)) {
		t.Fatal("expected nginx-local not flagged as prod")
	}
}

func TestDaemonMCPAuditPersistenceRulesAndDBExplain(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)

	dbFile := filepath.Join(tmp, "explain.db")
	edb, err := store.Open(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := edb.SQL().Exec(`CREATE TABLE widgets (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = edb.Close()
	if err := st.SaveDBConnection(store.DBConnection{ID: "c-exp", Label: "Explain", Engine: "sqlite", FilePath: dbFile, Env: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDBConnection(store.DBConnection{ID: "c-exp-prod", Label: "Explain Prod", Engine: "sqlite", FilePath: dbFile, Env: "production"}); err != nil {
		t.Fatal(err)
	}

	srv := daemon.NewServer(daemon.ServerConfig{Version: "10.1.0-test"})
	cfg := config.Config{MCP: config.MCPConfig{
		Mode:   daemon.MCPModeInteractiveWrite,
		Policy: config.MCPPolicyConfig{AllowNonProdSessionRules: true, MaxSessionRuleTTLMin: 15},
	}}
	host := &daemonRuntimeHost{db: st, sqlMgr: sqlMgr}
	wiring, err := wireDaemonMCPFromRuntime(srv, true, "10.1.0-test", cfg, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wiring.Close() }()

	// Persist redacted audit entry into SQLite mcp_audit_log and verify mcp.audit.list.
	b := &dev0dMCPBackend{host: host, auditStore: wiring.audit}
	tok := wiring.Token()
	b.Audit("db_query", daemon.MCPModeReadOnly, "ok", "ran with token="+tok+" password=supersecretvalue999")
	var rowSummary string
	if err := st.SQL().QueryRow(`SELECT summary FROM mcp_audit_log WHERE tool='db_query' ORDER BY seq DESC LIMIT 1`).Scan(&rowSummary); err != nil {
		t.Fatalf("expected daemon audit row in sqlite: %v", err)
	}
	if strings.Contains(rowSummary, tok) || strings.Contains(rowSummary, "supersecretvalue999") || !strings.Contains(rowSummary, "[REDACTED]") {
		t.Fatalf("expected secrets and bearer token redacted in sqlite audit, got %q", rowSummary)
	}

	// db_explain enforces db.ValidateQuery and prod analyze guard.
	if _, err := b.CallTool(context.Background(), "db_explain", map[string]any{"connId": "c-exp", "sql": "DELETE FROM widgets"}); err == nil {
		t.Fatal("expected db_explain to reject mutating SQL via db.ValidateQuery")
	}
	if _, err := b.CallTool(context.Background(), "db_explain", map[string]any{"connId": "c-exp-prod", "sql": "SELECT * FROM widgets", "analyze": true}); err == nil {
		t.Fatal("expected db_explain analyze=true on prod to require confirmProd=true")
	}
	if _, err := b.CallTool(context.Background(), "db_explain", map[string]any{"connId": "c-exp", "sql": "SELECT * FROM widgets"}); err != nil {
		t.Fatalf("expected db_explain SELECT to succeed: %v", err)
	}

	// Register IPC handlers and verify mcp.audit.list + mcp.policy.rule.{set,list,clear}.
	ep := testSocketEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := daemon.NewClient(ep, 2*time.Second)
	var auditResp struct {
		Entries []daemonMCPAuditEntry `json:"entries"`
		Total   int                   `json:"total"`
	}
	if err := client.Call(ctx, "mcp.audit.list", map[string]any{"limit": 10}, &auditResp); err != nil {
		t.Fatalf("mcp.audit.list: %v", err)
	}
	if auditResp.Total == 0 || len(auditResp.Entries) == 0 {
		t.Fatalf("expected persisted entries from mcp.audit.list, got %+v", auditResp)
	}

	var rule daemonMCPToolSessionRule
	if err := client.Call(ctx, "mcp.policy.rule.set", map[string]any{"tool": "db_write_query", "scope": "once", "ttlMinutes": 5}, &rule); err != nil {
		t.Fatalf("mcp.policy.rule.set: %v", err)
	}
	if rule.Tool != "db_write_query" || rule.UsesRemaining != 1 || !rule.NonProdOnly {
		t.Fatalf("unexpected rule returned: %+v", rule)
	}
	// Headless / prod calls must never consume session rule.
	if wiring.TryConsumeSessionRule("db_write_query", nil, false) {
		t.Fatal("session rule must not fire without GUI approver")
	}
	if _, err := wiring.Hub.RegisterApprover("win-1"); err != nil {
		t.Fatal(err)
	}
	if wiring.TryConsumeSessionRule("db_write_query", nil, true) {
		t.Fatal("session rule must never fire on prod call")
	}
	if !wiring.TryConsumeSessionRule("db_write_query", nil, false) {
		t.Fatal("expected non-prod once rule to consume with GUI approver")
	}
	var listed []daemonMCPToolSessionRule
	if err := client.Call(ctx, "mcp.policy.rule.list", nil, &listed); err != nil || len(listed) != 0 {
		t.Fatalf("expected once rule consumed, got %+v err=%v", listed, err)
	}
}

func TestDaemonMCPExecRedisToolUsesRESP2(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				hdr, err := r.ReadString('\n')
				if err != nil || !strings.HasPrefix(hdr, "*") {
					return
				}
				n, err := strconv.Atoi(strings.TrimRight(hdr[1:], "\r\n"))
				if err != nil {
					return
				}
				args := make([]string, 0, n)
				for range n {
					lh, err := r.ReadString('\n')
					if err != nil || !strings.HasPrefix(lh, "$") {
						return
					}
					l, err := strconv.Atoi(strings.TrimRight(lh[1:], "\r\n"))
					if err != nil {
						return
					}
					buf := make([]byte, l+2)
					for off := 0; off < len(buf); {
						rd, err := r.Read(buf[off:])
						if err != nil {
							return
						}
						off += rd
					}
					args = append(args, string(buf[:l]))
				}
				reply := strings.Join(args, "|")
				_, _ = fmt.Fprintf(c, "$%d\r\n%s\r\n", len(reply), reply)
			}(conn)
		}
	}()

	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-dev", Label: "Dev Redis", Host: "127.0.0.1", Port: port, Env: "local", TLSMode: "disable"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-ro", Label: "RO Redis", Host: "127.0.0.1", Port: port, Env: "local", ReadOnly: true, TLSMode: "disable"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRedisConnection(store.RedisConnection{ID: "r-prod", Label: "Prod Redis", Host: "127.0.0.1", Port: port, Env: "production", TLSMode: "disable"}); err != nil {
		t.Fatal(err)
	}

	b := &dev0dMCPBackend{host: &daemonRuntimeHost{db: st}}
	got, err := b.execRedisTool("r-dev", `GET "user:1"`, true, false)
	if err != nil || got != `"GET|user:1"` {
		t.Fatalf("read-only GET got=%q err=%v", got, err)
	}
	if _, err := b.execRedisTool("r-dev", "SET a 1", true, false); err == nil || !strings.Contains(err.Error(), "MCP read-only policy rejected") {
		t.Fatalf("expected read-only rejection, got %v", err)
	}
	if _, err := b.execRedisTool("r-dev", "FLUSHALL", false, true); err == nil || !strings.Contains(err.Error(), "MCP Safe Mode rejected") {
		t.Fatalf("expected Safe Mode rejection, got %v", err)
	}
	if _, err := b.execRedisTool("r-ro", "SET a 1", false, false); err == nil || !strings.Contains(err.Error(), "marked read-only") {
		t.Fatalf("expected read-only conn rejection, got %v", err)
	}
	if _, err := b.execRedisTool("r-prod", "SET a 1", false, false); err == nil || !strings.Contains(err.Error(), "confirmProd=true") {
		t.Fatalf("expected prod confirm guard, got %v", err)
	}
	got, err = b.execRedisTool("r-prod", `SET "k:1" "hello world"`, false, true)
	if err != nil || got != `"SET|k:1|hello world"` {
		t.Fatalf("confirmed prod SET got=%q err=%v", got, err)
	}
}
