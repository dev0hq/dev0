package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/store"
)

func TestMCPV6ToolsResourcesAndPrompts(t *testing.T) {
	a, _ := newTestApp(t)
	siteDir := filepath.Join(t.TempDir(), "demo.test")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	envBody := strings.Join([]string{
		"APP_NAME=DemoApp",
		"APP_ENV=local",
		"APP_KEY=base64:supersecretappkey==",
		"DB_PASSWORD=my-db-pass-123",
		"STRIPE_SECRET_KEY=sk_test_secret_999",
		"CUSTOM_DSN=postgres://admin:dsnpass@127.0.0.1:5432/app",
		"PUBLIC_URL=http://demo.test",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(siteDir, ".env"), []byte(envBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.db.SaveRegisteredSite(store.RegisteredSite{
		ID:      "site-demo",
		Domain:  "demo.test",
		Path:    siteDir,
		Runtime: "php",
	}); err != nil {
		t.Fatal(err)
	}

	// Capture a proxy exchange with sensitive headers and body secrets.
	hm := testMod[*HTTPModule](t, a, "http")
	hm.RecordCapturedExchange(httpclient.CapturedExchange{
		Method:      "POST",
		URL:         "http://demo.test/api?token=urltokensecret",
		Host:        "demo.test",
		StatusCode:  502,
		ReqHeaders:  map[string]string{"Authorization": "Bearer super-bearer-jwt", "Cookie": "sid=cookieval", "Content-Type": "application/json"},
		ReqBody:     `{"password":"req-body-password","ok":true}`,
		RespHeaders: map[string]string{"Set-Cookie": "sid=newcookie", "X-Api-Key": "headerapikey"},
		RespBody:    strings.Repeat("x", maxMCPProxyBodyPreview+200),
	})

	// tools/list includes all 6 read-only and 3 write-gated v6 tools.
	listResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 1, Method: "tools/list"})
	listRaw, _ := json.Marshal(listResp.Result)
	for _, want := range []string{
		"topology_get", "db_explain", "db_diff_schema", "git_worktree_list",
		"remote_services_status", "proxy_recent_requests",
		"worktree_provision", "worktree_teardown", "http_run_collection",
	} {
		if !strings.Contains(string(listRaw), `"`+want+`"`) {
			t.Fatalf("expected tool %q in tools/list", want)
		}
	}

	// Mutating v6 tools blocked in default read-only mode.
	for _, mut := range []string{"worktree_provision", "worktree_teardown", "http_run_collection"} {
		params, _ := json.Marshal(map[string]any{"name": mut, "arguments": map[string]any{}})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 2, Method: "tools/call", Params: params})
		if m, _ := resp.Result.(map[string]any); m["isError"] != true {
			t.Fatalf("expected %s blocked in read-only mode, got %+v", mut, resp)
		}
	}

	// proxy_recent_requests redacts headers, URLs, bodies, and caps length.
	prParams, _ := json.Marshal(map[string]any{"name": "proxy_recent_requests", "arguments": map[string]any{"limit": 10}})
	prResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 3, Method: "tools/call", Params: prParams})
	prRaw, _ := json.Marshal(prResp.Result)
	for _, secret := range []string{"urltokensecret", "super-bearer-jwt", "cookieval", "req-body-password", "newcookie", "headerapikey"} {
		if strings.Contains(string(prRaw), secret) {
			t.Fatalf("proxy_recent_requests leaked secret %q: %s", secret, string(prRaw))
		}
	}
	var prEnvelope struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(prRaw, &prEnvelope); err != nil || len(prEnvelope.Content) != 1 {
		t.Fatalf("unexpected proxy_recent_requests envelope: %s (err=%v)", string(prRaw), err)
	}
	var prPayload struct {
		Count    int                           `json:"count"`
		Requests []httpclient.CapturedExchange `json:"requests"`
	}
	if err := json.Unmarshal([]byte(prEnvelope.Content[0].Text), &prPayload); err != nil {
		t.Fatalf("invalid proxy_recent_requests JSON: %v\ntext=%s", err, prEnvelope.Content[0].Text)
	}
	if prPayload.Count != 1 || len(prPayload.Requests) != 1 || !prPayload.Requests[0].Truncated {
		t.Fatalf("expected 1 truncated exchange, got %+v", prPayload)
	}

	// Resources list & read including redacted dev0://site/<domain>/env.
	resList := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 4, Method: "resources/list"})
	resListRaw, _ := json.Marshal(resList.Result)
	for _, uri := range []string{"dev0://topology", "dev0://workspace/active", "dev0://site/{domain}/env"} {
		if !strings.Contains(string(resListRaw), uri) {
			t.Fatalf("expected resource %q in resources/list: %s", uri, string(resListRaw))
		}
	}
	for _, uri := range []string{"dev0://topology", "dev0://workspace/active", "dev0://site/demo.test/env"} {
		params, _ := json.Marshal(map[string]string{"uri": uri})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 5, Method: "resources/read", Params: params})
		if resp.Error != nil {
			t.Fatalf("resources/read %s failed: %+v", uri, resp.Error)
		}
		if uri == "dev0://site/demo.test/env" {
			raw, _ := json.Marshal(resp.Result)
			for _, secret := range []string{"supersecretappkey", "my-db-pass-123", "sk_test_secret_999", "dsnpass"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("dev0://site/demo.test/env leaked secret %q: %s", secret, string(raw))
				}
			}
			if !strings.Contains(string(raw), "DemoApp") || !strings.Contains(string(raw), "[REDACTED]") {
				t.Fatalf("expected safe key preserved and secrets redacted: %s", string(raw))
			}
		}
	}

	// Path traversal rejected in site env resource URI.
	travParams, _ := json.Marshal(map[string]string{"uri": "dev0://site/../secret/env"})
	travResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 6, Method: "resources/read", Params: travParams})
	if travResp.Error == nil {
		t.Fatalf("expected traversal URI rejected, got %+v", travResp)
	}

	// Prompts list & get.
	pList := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 7, Method: "prompts/list"})
	pListRaw, _ := json.Marshal(pList.Result)
	for _, name := range []string{"diagnose_502", "review_pr_locally", "analyze_slow_sql"} {
		if !strings.Contains(string(pListRaw), `"`+name+`"`) {
			t.Fatalf("expected prompt %q in prompts/list", name)
		}
	}
	for _, tc := range []struct {
		name string
		args map[string]string
	}{
		{"diagnose_502", map[string]string{"domain": "demo.test"}},
		{"review_pr_locally", map[string]string{"site": "demo.test", "branch": "feat/x"}},
		{"analyze_slow_sql", map[string]string{"connId": "dev", "sql": "SELECT * FROM users WHERE token='secret123'"}},
	} {
		params, _ := json.Marshal(map[string]any{"name": tc.name, "arguments": tc.args})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 8, Method: "prompts/get", Params: params})
		if resp.Error != nil {
			t.Fatalf("prompts/get %s failed: %+v", tc.name, resp.Error)
		}
		raw, _ := json.Marshal(resp.Result)
		if strings.Contains(string(raw), "secret123") {
			t.Fatalf("prompt %s leaked secret: %s", tc.name, string(raw))
		}
	}

	// SQLite DB explain & schema diff read-only tools.
	dbA := filepath.Join(t.TempDir(), "a.db")
	dbB := filepath.Join(t.TempDir(), "b.db")
	for _, p := range []string{dbA, dbB} {
		h, err := store.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		sqlStmt := `CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT)`
		if p == dbB {
			sqlStmt = `CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT, name TEXT)`
		}
		if _, err := h.SQL().Exec(sqlStmt); err != nil {
			t.Fatal(err)
		}
		_ = h.Close()
	}
	_ = a.db.SaveDBConnection(store.DBConnection{ID: "db_a", Label: "A", Engine: "sqlite", FilePath: dbA, Env: "local"})
	_ = a.db.SaveDBConnection(store.DBConnection{ID: "db_b", Label: "B", Engine: "sqlite", FilePath: dbB, Env: "local"})

	expParams, _ := json.Marshal(map[string]any{"name": "db_explain", "arguments": map[string]any{"connId": "db_a", "sql": "SELECT * FROM users"}})
	expResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 9, Method: "tools/call", Params: expParams})
	if m, _ := expResp.Result.(map[string]any); m["isError"] == true {
		t.Fatalf("db_explain failed: %+v", expResp)
	}

	diffParams, _ := json.Marshal(map[string]any{"name": "db_diff_schema", "arguments": map[string]any{"sourceConnId": "db_a", "targetConnId": "db_b"}})
	diffResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 10, Method: "tools/call", Params: diffParams})
	if m, _ := diffResp.Result.(map[string]any); m["isError"] == true {
		t.Fatalf("db_diff_schema failed: %+v", diffResp)
	}

	// Ensure worktree_list and remote_services_status succeed cleanly.
	for _, tn := range []string{"git_worktree_list", "remote_services_status", "topology_get"} {
		params, _ := json.Marshal(map[string]any{"name": tn, "arguments": map[string]any{}})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 11, Method: "tools/call", Params: params})
		if m, _ := resp.Result.(map[string]any); m["isError"] == true {
			t.Fatalf("%s failed: %+v", tn, resp)
		}
	}
}

func TestMCPV6PluginToolFederation(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.MCP.Enabled = true
	a.setConfig(cfg)

	pm := testMod[*PluginsModule](t, a, "plugins")
	if err := a.db.ApplyModuleMigrations(pm.Manifest().ID, pm.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations(plugins): %v", err)
	}
	if err := pm.Init(a.host.deps); err != nil {
		t.Fatalf("pm.Init: %v", err)
	}
	t.Cleanup(func() { _ = pm.Close() })
	writeV4TestPlugin(t, a.paths.BaseDir, "fed-demo", []string{plugins.CapMCPTool})
	if _, err := pm.api.ApprovePlugin("fed-demo"); err != nil {
		t.Fatalf("ApprovePlugin: %v", err)
	}
	if _, err := pm.api.StartPlugin("fed-demo"); err != nil {
		t.Fatalf("StartPlugin: %v", err)
	}
	t.Cleanup(func() { _ = pm.api.StopPlugin("fed-demo") })

	// Ensure federated tools appear in tools/list as plugin:<id>:<tool>.
	listResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 1, Method: "tools/list"})
	listRaw, _ := json.Marshal(listResp.Result)
	if !strings.Contains(string(listRaw), "plugin:fed-demo:demo.read") || !strings.Contains(string(listRaw), "plugin:fed-demo:demo.write") {
		t.Fatalf("expected federated plugin tools in tools/list, got %s", string(listRaw))
	}

	// Read-only federated tool allowed in read-only mode.
	readParams, _ := json.Marshal(map[string]any{
		"name":      "plugin:fed-demo:demo.read",
		"arguments": map[string]any{"token": "ghp_1234567890abcdef1234567890abcdef1234"},
	})
	readResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 2, Method: "tools/call", Params: readParams})
	if m, _ := readResp.Result.(map[string]any); m["isError"] == true {
		t.Fatalf("expected read-only federated plugin tool allowed, got %+v", readResp)
	}

	// Mutating federated tool blocked in read-only mode.
	writeParams, _ := json.Marshal(map[string]any{
		"name":      "plugin:fed-demo:demo.write",
		"arguments": map[string]any{"secret": "hidden-plugin-val"},
	})
	roWriteResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 3, Method: "tools/call", Params: writeParams})
	if m, _ := roWriteResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected mutating federated plugin tool blocked in read-only mode, got %+v", roWriteResp)
	}

	// Mutating federated tool fails closed when headless in interactive-write mode.
	a.SetMCPApproverConnected(false)
	headlessPolicy := MCPPolicy{Mode: MCPModeInteractiveWrite, ConfirmWriteErr: a.requestMCPWriteApprovalErr}
	headlessFrame, _ := json.Marshal(mcpRequest{JSONRPC: "2.0", ID: 4, Method: "tools/call", Params: writeParams})
	headlessResp, _ := a.processMCPFrame(headlessFrame, headlessPolicy)
	hRaw, _ := json.Marshal(headlessResp.Result)
	if !strings.Contains(strings.ToLower(string(hRaw)), "no gui approver") {
		t.Fatalf("expected ErrMCPNoGUIApprover for mutating plugin tool when headless, got %s", string(hRaw))
	}

	// Mutating federated tool succeeds when approved via interactive-write policy.
	approvePolicy := MCPPolicy{
		Mode: MCPModeInteractiveWrite,
		ConfirmWrite: func(tool string, _ json.RawMessage) bool {
			return tool == "plugin:fed-demo:demo.write"
		},
	}
	okResp, _ := a.processMCPFrame(headlessFrame, approvePolicy)
	if m, _ := okResp.Result.(map[string]any); m["isError"] == true {
		t.Fatalf("expected approved mutating federated plugin tool to succeed, got %+v", okResp)
	}

	// Verify SQLite audit ring recorded plugin calls without leaking secrets.
	audit := a.ListMCPAuditLog()
	var sawPluginAudit bool
	for _, entry := range audit {
		if strings.HasPrefix(entry.Tool, "plugin:fed-demo:") {
			sawPluginAudit = true
		}
		if strings.Contains(entry.Summary, "ghp_1234567890abcdef1234567890abcdef1234") || strings.Contains(entry.Summary, "hidden-plugin-val") {
			t.Fatalf("audit leaked secret: %+v", entry)
		}
	}
	if !sawPluginAudit {
		t.Fatalf("expected federated plugin audit entries in SQLite ring, got %+v", audit)
	}

	_ = config.CurrentSchemaVersion
}
