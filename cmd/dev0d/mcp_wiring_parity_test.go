package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/mcpcore"
	"github.com/dev0hq/dev0/internal/store"
)

func postDaemonMCP(t *testing.T, url, token, body string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return buf.String()
}

func TestDaemonMCPSessionRuleAutoApproveAndProdGuard(t *testing.T) {
	tmp := t.TempDir()
	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sqlMgr := db.NewManager(nil)
	t.Cleanup(sqlMgr.ClosePools)

	dbFile := filepath.Join(tmp, "app.db")
	edb, err := store.Open(dbFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := edb.SQL().Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT)`); err != nil {
		t.Fatal(err)
	}
	_ = edb.Close()
	if err := st.SaveDBConnection(store.DBConnection{ID: "c-dev", Label: "Dev", Engine: "sqlite", FilePath: dbFile, Env: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDBConnection(store.DBConnection{ID: "c-prod", Label: "Prod", Engine: "sqlite", FilePath: dbFile, Env: "production"}); err != nil {
		t.Fatal(err)
	}

	paths, err := config.ResolvePaths(filepath.Join(tmp, "cfg"))
	if err != nil {
		t.Fatal(err)
	}
	_ = paths.EnsureDirs()
	cfg := config.Defaults(paths)
	cfg.MCP.Enabled = true
	cfg.MCP.Mode = daemon.MCPModeInteractiveWrite
	cfg.MCP.Policy.AllowNonProdSessionRules = true
	cfg.MCP.Policy.MaxSessionRuleTTLMin = 15
	if err := config.Save(paths, cfg); err != nil {
		t.Fatal(err)
	}

	srv := daemon.NewServer(daemon.ServerConfig{Version: "11.0.0-test"})
	host := &daemonRuntimeHost{paths: paths, db: st, sqlMgr: sqlMgr}
	wiring, err := wireDaemonMCPFromRuntime(srv, true, "11.0.0-test", cfg, host, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = wiring.Close() }()

	// Register a non-prod "once" session rule on db_write_query.
	if _, err := wiring.rules.set(cfg, "db_write_query", "once", 5); err != nil {
		t.Fatal(err)
	}
	url := wiring.Hub.Status().URL
	tok := wiring.Token()

	// 1. Without a GUI approver, session rule must NOT auto-approve (fail closed).
	respNoAppr := postDaemonMCP(t, url, tok, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"db_write_query","arguments":{"connId":"c-dev","sql":"INSERT INTO items (name) VALUES ('a')"}}}`)
	if !strings.Contains(respNoAppr, daemon.ErrMCPNoGUIApprover.Error()) {
		t.Fatalf("expected ErrMCPNoGUIApprover when headless, got %s", respNoAppr)
	}

	// 2. Attach GUI approver -> prod call must NOT consume the rule (times out/denied).
	if _, err := wiring.Hub.RegisterApprover("win-1"); err != nil {
		t.Fatal(err)
	}
	callCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	prodReq, _ := http.NewRequestWithContext(callCtx, http.MethodPost, url, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"db_write_query","arguments":{"connId":"c-prod","sql":"INSERT INTO items (name) VALUES ('p')"}}}`))
	prodReq.Header.Set("Authorization", "Bearer "+tok)
	prodReq.Header.Set("Content-Type", "application/json")
	if r, rErr := http.DefaultClient.Do(prodReq); rErr == nil {
		_ = r.Body.Close()
	}
	if len(wiring.rules.list()) != 1 {
		t.Fatalf("expected prod call NOT to consume non-prod session rule, remaining=%d", len(wiring.rules.list()))
	}

	// 3. Non-prod call auto-approves immediately without hitting relay and consumes the once rule.
	okResp := postDaemonMCP(t, url, tok, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"db_write_query","arguments":{"connId":"c-dev","sql":"INSERT INTO items (name) VALUES ('ok')"}}}`)
	if strings.Contains(okResp, `"isError":true`) {
		t.Fatalf("expected non-prod session rule auto-approve to succeed, got %s", okResp)
	}
	if len(wiring.rules.list()) != 0 {
		t.Fatalf("expected once rule consumed after auto-approval, remaining=%d", len(wiring.rules.list()))
	}
	entries, _ := wiring.audit.list(20, 0)
	var sawAuto bool
	for _, e := range entries {
		if e.Status == "approved" && strings.Contains(e.Summary, "session rule") {
			sawAuto = true
		}
	}
	if !sawAuto {
		t.Fatalf("expected audit log to record session rule auto-approval, got %+v", entries)
	}
}

func TestDaemonMCPHeadlessProvidersParity(t *testing.T) {
	tmp := t.TempDir()
	paths, err := config.ResolvePaths(filepath.Join(tmp, "cfg"))
	if err != nil {
		t.Fatal(err)
	}
	_ = paths.EnsureDirs()
	wwwRoot := filepath.Join(tmp, "www")
	_ = os.MkdirAll(wwwRoot, 0o755)
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{wwwRoot}
	_ = config.Save(paths, cfg)

	st, err := store.Open(filepath.Join(tmp, "dev0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, _ = st.SQL().Exec(`CREATE TABLE IF NOT EXISTS trusted_workspaces (path TEXT PRIMARY KEY, manifest_sha256 TEXT NOT NULL, approved_at TEXT NOT NULL)`)
	_, _ = st.SQL().Exec(`CREATE TABLE IF NOT EXISTS http_collections (id TEXT PRIMARY KEY, name TEXT NOT NULL, parent_id TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`)
	_, _ = st.SQL().Exec(`CREATE TABLE IF NOT EXISTS http_requests (id TEXT PRIMARY KEY, collection_id TEXT NOT NULL, name TEXT NOT NULL, request_json TEXT NOT NULL, secret_ref TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL)`)

	host := &daemonRuntimeHost{
		paths:        paths,
		db:           st,
		trafficProxy: httpclient.NewTrafficProxy(store.Redact),
	}
	host.mailWiring = newDaemonMailWiring(host, nil)
	b := &dev0dMCPBackend{version: "11.0.0-test", host: host}

	// Catalog parity with mcpcore.
	if len(b.ListTools()) != len(mcpcore.AllTools()) {
		t.Fatalf("tool count mismatch: dev0d=%d mcpcore=%d", len(b.ListTools()), len(mcpcore.AllTools()))
	}
	if len(b.ListResources()) != len(mcpcore.AllResources()) {
		t.Fatalf("resource count mismatch: dev0d=%d mcpcore=%d", len(b.ListResources()), len(mcpcore.AllResources()))
	}
	if len(b.ListPrompts()) != len(mcpcore.AllPrompts()) {
		t.Fatalf("prompt count mismatch: dev0d=%d mcpcore=%d", len(b.ListPrompts()), len(mcpcore.AllPrompts()))
	}

	// 1. proxy_recent_requests captures & redacts DaemonProxyTap events.
	recordDaemonProxyTap(host.TrafficProxy(), daemon.ProxyTapEvent{
		Method:      "GET",
		URL:         "/api/health",
		Host:        "demo.test",
		StatusCode:  200,
		DurationMs:  12,
		ReqHeaders:  map[string]string{"Authorization": "Bearer supersecret", "Cookie": "sid=xyz"},
		RespHeaders: map[string]string{"Set-Cookie": "a=b"},
		RespBody:    strings.Repeat("x", 3000),
	})
	rawProxy, err := b.CallTool(context.Background(), "proxy_recent_requests", map[string]any{"limit": float64(10)})
	if err != nil {
		t.Fatalf("proxy_recent_requests: %v", err)
	}
	pm := rawProxy.(map[string]any)
	reqs := pm["requests"].([]httpclient.CapturedExchange)
	if len(reqs) != 1 || reqs[0].ReqHeaders["Authorization"] != "[REDACTED]" || reqs[0].RespHeaders["Set-Cookie"] != "[REDACTED]" || !reqs[0].Truncated {
		t.Fatalf("unexpected proxy_recent_requests result: %+v", reqs)
	}

	// 2. topology_get and dev0://topology return matching shape.
	topoRes, err := b.ReadResource(context.Background(), "dev0://topology")
	if err != nil {
		t.Fatalf("dev0://topology: %v", err)
	}
	topo := topoRes.(map[string]any)
	for _, key := range []string{"generatedAt", "nodes", "edges", "conflicts", "sparklines", "windowSec", "worktreeCount"} {
		if _, ok := topo[key]; !ok {
			t.Fatalf("dev0://topology missing key %q", key)
		}
	}

	// 3. dev0://workspace/active returns overlays & trust status; workspace_up fails closed when untrusted.
	wsDir := filepath.Join(wwwRoot, "myws")
	_ = os.MkdirAll(wsDir, 0o755)
	manifestBytes := []byte(`{"schemaVersion":9,"services":[],"activeOverlay":"dev","overlays":{"dev":{"env":{"APP_ENV":"local"}}}}`)
	if err := os.WriteFile(filepath.Join(wsDir, ".dev0.json"), manifestBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CallTool(context.Background(), "workspace_up", map[string]any{"path": wsDir}); err == nil {
		t.Fatal("expected workspace_up to fail closed for untrusted workspace")
	}
	sum := sha256.Sum256(manifestBytes)
	_, _ = st.SQL().Exec(`INSERT INTO trusted_workspaces (path, manifest_sha256, approved_at) VALUES (?, ?, ?)`, wsDir, hex.EncodeToString(sum[:]), time.Now().UTC().Format(time.RFC3339))
	_ = st.SetKV(daemonActiveWorkspaceKVKey, wsDir)
	wsRes, err := b.ReadResource(context.Background(), "dev0://workspace/active")
	if err != nil {
		t.Fatalf("dev0://workspace/active: %v", err)
	}
	wsMap := wsRes.(map[string]any)
	if wsMap["active"] != true || wsMap["path"] != wsDir {
		t.Fatalf("unexpected dev0://workspace/active: %+v", wsMap)
	}

	// 4. doctor and mailpit_list return valid payloads headless.
	if _, err := b.CallTool(context.Background(), "doctor", nil); err != nil {
		t.Fatalf("doctor: %v", err)
	}
	if _, err := b.CallTool(context.Background(), "mailpit_list", nil); err != nil {
		t.Fatalf("mailpit_list: %v", err)
	}

	// 5. http_run_collection executes against a local loopback httptest.Server.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer echo.Close()
	reqJSON, _ := json.Marshal(httpclient.Request{Method: http.MethodGet, URL: echo.URL})
	_, _ = st.SQL().Exec(`INSERT INTO http_collections (id, name, parent_id, created_at) VALUES ('col1', 'Smoke', '', ?)`, time.Now().UTC().Format(time.RFC3339))
	_, _ = st.SQL().Exec(`INSERT INTO http_requests (id, collection_id, name, request_json, secret_ref, updated_at) VALUES ('r1', 'col1', 'Ping', ?, '', ?)`, string(reqJSON), time.Now().UTC().Format(time.RFC3339))
	runRes, err := b.CallTool(context.Background(), "http_run_collection", map[string]any{"collectionId": "col1"})
	if err != nil {
		t.Fatalf("http_run_collection: %v", err)
	}
	cr := runRes.(httpclient.CollectionRunResult)
	if cr.TotalSteps != 1 || cr.PassedSteps != 1 {
		t.Fatalf("unexpected collection run result: %+v", cr)
	}

	// 6. Runtime provider RPCs (php.pools.list, dns.status, vhosts.generate) register cleanly.
	srv := daemon.NewServer(daemon.ServerConfig{Version: "11.0.0-test"})
	if err := registerRuntimeProviderHandlers(srv, host, nil); err != nil {
		t.Fatalf("registerRuntimeProviderHandlers: %v", err)
	}
	if stDNS := host.GetDNSStatus(); stDNS.Running {
		t.Fatalf("expected DNS initially stopped, got %+v", stDNS)
	}
	if pools := host.ListPHPPools(); pools == nil {
		t.Fatal("expected non-nil ListPHPPools slice")
	}
	if _, err := host.GenerateWebServerConfig("native"); err != nil {
		t.Fatalf("GenerateWebServerConfig native: %v", err)
	}
}
