package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/logs"
)

func TestServeMCPInitializeListAndReadOnlyGuards(t *testing.T) {
	buf := logs.NewRingBuffer(20)
	buf.Append("app", "info", "started ok")
	a := &App{logBuf: buf}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"logs_tail","arguments":{"limit":5}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"db_query","arguments":{"connId":"c1","sql":"DROP TABLE users"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"redis_cmd","arguments":{"connId":"r1","command":"FLUSHALL"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := a.ServeMCP(strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d: %s", len(lines), out.String())
	}
	var dropResp, flushResp mcpResponse
	_ = json.Unmarshal([]byte(lines[3]), &dropResp)
	_ = json.Unmarshal([]byte(lines[4]), &flushResp)
	if m, _ := dropResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected DROP TABLE rejected by MCP read-only guard: %s", lines[3])
	}
	if m, _ := flushResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected FLUSHALL rejected by MCP read-only guard: %s", lines[4])
	}
}

func TestMCPResourcesListAndRead(t *testing.T) {
	buf := logs.NewRingBuffer(150)
	for i := 0; i < 120; i++ {
		buf.Append("app", "info", fmt.Sprintf("line-%d", i))
	}
	buf.Append("app", "warn", "token=super-secret-value-123456")
	a := &App{logBuf: buf}

	initResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 1, Method: "initialize"})
	initMap, _ := initResp.Result.(map[string]any)
	caps, _ := initMap["capabilities"].(map[string]any)
	if _, ok := caps["resources"]; !ok {
		t.Fatalf("expected resources capability in initialize response: %#v", initResp)
	}
	if _, ok := caps["prompts"]; !ok {
		t.Fatalf("expected prompts capability in initialize response: %#v", initResp)
	}

	listResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 2, Method: "resources/list"})
	listRaw, _ := json.Marshal(listResp.Result)
	for _, want := range []string{"dev0://sites", "dev0://services", "dev0://logs/recent"} {
		if !strings.Contains(string(listRaw), want) {
			t.Fatalf("expected resource %q in resources/list: %s", want, listRaw)
		}
	}

	for _, uri := range []string{"dev0://sites", "dev0://services", "dev0://logs/recent"} {
		params, _ := json.Marshal(map[string]string{"uri": uri})
		resp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 3, Method: "resources/read", Params: params})
		if resp.Error != nil {
			t.Fatalf("resources/read %s failed: %+v", uri, resp.Error)
		}
		resMap, _ := resp.Result.(map[string]any)
		contents, _ := resMap["contents"].([]map[string]any)
		if len(contents) != 1 || contents[0]["uri"] != uri {
			t.Fatalf("unexpected contents for %s: %#v", uri, resp.Result)
		}
		text, _ := contents[0]["text"].(string)
		if uri == "dev0://logs/recent" {
			if strings.Contains(text, "super-secret-value-123456") {
				t.Fatalf("expected secret redacted in dev0://logs/recent: %s", text)
			}
			if !strings.Contains(text, "[REDACTED]") {
				t.Fatalf("expected [REDACTED] marker in dev0://logs/recent: %s", text)
			}
			var entries []logs.Entry
			if err := json.Unmarshal([]byte(text), &entries); err != nil {
				t.Fatalf("dev0://logs/recent invalid json: %v", err)
			}
			if len(entries) != 100 {
				t.Fatalf("expected 100 recent log entries, got %d", len(entries))
			}
		}
	}

	missingParams, _ := json.Marshal(map[string]string{"uri": "dev0://nope"})
	missingResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 4, Method: "resources/read", Params: missingParams})
	if missingResp.Error == nil || missingResp.Error.Code != -32002 {
		t.Fatalf("expected -32002 for unknown resource, got %+v", missingResp)
	}
}

func TestMCPPromptsListAndGet(t *testing.T) {
	a := &App{}

	listResp := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 1, Method: "prompts/list"})
	listRaw, _ := json.Marshal(listResp.Result)
	for _, want := range []string{"diagnose_site", "inspect_slow_query"} {
		if !strings.Contains(string(listRaw), want) {
			t.Fatalf("expected prompt %q in prompts/list: %s", want, listRaw)
		}
	}

	// Optional domain omitted
	p1Params, _ := json.Marshal(map[string]any{"name": "diagnose_site"})
	p1 := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 2, Method: "prompts/get", Params: p1Params})
	if p1.Error != nil {
		t.Fatalf("diagnose_site without domain failed: %+v", p1.Error)
	}

	// Optional domain provided
	p2Params, _ := json.Marshal(map[string]any{"name": "diagnose_site", "arguments": map[string]string{"domain": "app.test"}})
	p2 := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 3, Method: "prompts/get", Params: p2Params})
	p2Raw, _ := json.Marshal(p2.Result)
	if p2.Error != nil || !strings.Contains(string(p2Raw), "app.test") {
		t.Fatalf("diagnose_site with domain unexpected: %+v", p2)
	}

	// Missing required args for inspect_slow_query
	p3Params, _ := json.Marshal(map[string]any{"name": "inspect_slow_query", "arguments": map[string]string{"connId": "c1"}})
	p3 := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 4, Method: "prompts/get", Params: p3Params})
	if p3.Error == nil || p3.Error.Code != -32602 {
		t.Fatalf("expected -32602 when sql missing, got %+v", p3)
	}

	// Valid inspect_slow_query
	p4Params, _ := json.Marshal(map[string]any{
		"name":      "inspect_slow_query",
		"arguments": map[string]string{"connId": "local-pg", "sql": "SELECT * FROM users WHERE password='secret-value'"},
	})
	p4 := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 5, Method: "prompts/get", Params: p4Params})
	if p4.Error != nil {
		t.Fatalf("inspect_slow_query failed: %+v", p4.Error)
	}
	p4Raw, _ := json.Marshal(p4.Result)
	if !strings.Contains(string(p4Raw), "local-pg") || strings.Contains(string(p4Raw), "secret-value") {
		t.Fatalf("unexpected inspect_slow_query result: %s", p4Raw)
	}

	// Unknown prompt
	p5Params, _ := json.Marshal(map[string]any{"name": "unknown_prompt"})
	p5 := a.handleMCPRequest(mcpRequest{JSONRPC: "2.0", ID: 6, Method: "prompts/get", Params: p5Params})
	if p5.Error == nil || p5.Error.Code != -32602 {
		t.Fatalf("expected -32602 for unknown prompt, got %+v", p5)
	}
}

func TestMCPPolicyFailClosed(t *testing.T) {
	args := json.RawMessage(`{"target":"demo"}`)

	cases := []struct {
		name      string
		policy    MCPPolicy
		mutating  bool
		wantAllow bool
	}{
		{name: "empty mode rejects mutating", policy: MCPPolicy{}, mutating: true, wantAllow: false},
		{name: "read-only rejects mutating", policy: DefaultMCPPolicy(), mutating: true, wantAllow: false},
		{name: "unknown mode rejects mutating", policy: MCPPolicy{Mode: "yolo"}, mutating: true, wantAllow: false},
		{name: "interactive-write nil callback rejects", policy: MCPPolicy{Mode: MCPModeInteractiveWrite}, mutating: true, wantAllow: false},
		{
			name: "interactive-write false callback rejects",
			policy: MCPPolicy{
				Mode:         MCPModeInteractiveWrite,
				ConfirmWrite: func(string, json.RawMessage) bool { return false },
			},
			mutating:  true,
			wantAllow: false,
		},
		{
			name: "interactive-write true callback allows",
			policy: MCPPolicy{
				Mode:         MCPModeInteractiveWrite,
				ConfirmWrite: func(tool string, a json.RawMessage) bool { return tool == "write_tool" && bytes.Equal(a, args) },
			},
			mutating:  true,
			wantAllow: true,
		},
		{name: "read-only allows non-mutating", policy: DefaultMCPPolicy(), mutating: false, wantAllow: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.AllowCall("write_tool", tc.mutating, args)
			if tc.wantAllow && err != nil {
				t.Fatalf("expected allow, got error: %v", err)
			}
			if !tc.wantAllow && err == nil {
				t.Fatal("expected fail-closed rejection, got nil error")
			}
		})
	}

	// Ensure Safe Mode remains enforced on db_query even with interactive-write approved.
	a := &App{}
	confirmCalled := false
	policy := MCPPolicy{
		Mode: MCPModeInteractiveWrite,
		ConfirmWrite: func(string, json.RawMessage) bool {
			confirmCalled = true
			return true
		},
	}
	dropFrame := []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"db_query","arguments":{"connId":"c1","sql":"DROP TABLE users"}}}`)
	resp, _ := a.processMCPFrame(dropFrame, policy)
	if m, _ := resp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected DROP TABLE still blocked by Safe Mode: %+v", resp)
	}
	if confirmCalled {
		t.Fatal("ConfirmWrite should not be invoked for read-only tool guarded by Safe Mode")
	}
}

func TestMCPLoopbackHandlerSecurity(t *testing.T) {
	const secretToken = "mcp-loopback-test-token"
	buf := logs.NewRingBuffer(10)
	buf.Append("app", "info", "ok")
	a := &App{logBuf: buf}
	handler := a.NewMCPLoopbackHandler(secretToken)

	validBody := `{"jsonrpc":"2.0","id":1,"method":"resources/list"}`

	// Reject non-loopback IPv4
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "192.168.1.50:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback IPv4, got %d", rec.Code)
	}

	// Reject non-127.0.0.1 loopback address (127.0.0.2)
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.2:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for 127.0.0.2, got %d", rec.Code)
	}

	// Reject non-loopback Host header (DNS rebinding)
	for _, badHost := range []string{"evil.example.com", "127.0.0.2:54321", "localhost.evil.com:54321", "127.0.0.1:notaport"} {
		req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
		req.RemoteAddr = "127.0.0.1:54321"
		req.Host = badHost
		req.Header.Set("Authorization", "Bearer "+secretToken)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for bad Host %q, got %d", badHost, rec.Code)
		}
	}

	// Reject non-loopback or null Origin header (CSRF)
	for _, badOrigin := range []string{"https://evil.example.com", "null", "http://localhost.evil.com:3000", "javascript:alert(1)", "http://user@127.0.0.1:3000"} {
		req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
		req.RemoteAddr = "127.0.0.1:54321"
		req.Host = "127.0.0.1:54321"
		req.Header.Set("Origin", badOrigin)
		req.Header.Set("Authorization", "Bearer "+secretToken)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for bad Origin %q, got %d", badOrigin, rec.Code)
		}
	}

	// Reject GET on loopback
	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1:54321/mcp", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", rec.Code)
	}

	// Reject missing token
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:54321/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing token, got %d", rec.Code)
	}

	// Reject bad token
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:54321/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", rec.Code)
	}

	// Reject empty configured token even with empty Bearer header
	emptyHandler := a.NewMCPLoopbackHandler("")
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:54321/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer ")
	rec = httptest.NewRecorder()
	emptyHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when handler configured with empty token, got %d", rec.Code)
	}

	// Reject oversized body (> 1 MiB)
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("a", maxMCPHTTPBodyBytes+10) + `"}}`
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:54321/mcp", strings.NewReader(big))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >1 MiB body, got %d", rec.Code)
	}

	// Accept valid IPv4/IPv6 loopback POST with Bearer token and optional loopback Origin
	for _, tc := range []struct {
		remote string
		host   string
		origin string
	}{
		{"127.0.0.1:54321", "127.0.0.1:54321", ""},
		{"[::1]:54321", "[::1]:54321", "http://[::1]:3000"},
		{"127.0.0.1:54321", "localhost:54321", "http://localhost:54321"},
	} {
		req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
		req.RemoteAddr = tc.remote
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		req.Header.Set("Authorization", "Bearer "+secretToken)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			body, _ := io.ReadAll(rec.Body)
			t.Fatalf("expected 200 for %+v, got %d: %s", tc, rec.Code, body)
		}
		var resp mcpResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response for %+v: %v", tc, err)
		}
		if resp.Error != nil {
			t.Fatalf("unexpected JSON-RPC error for %+v: %+v", tc, resp.Error)
		}
	}

	// Verify token was never written to log ring buffer
	for _, entry := range a.logBuf.Query("all", "all", "", 50) {
		if strings.Contains(entry.Message, secretToken) {
			t.Fatal("MCP loopback bearer token leaked into logs")
		}
	}
}

func TestMCPLoopbackHubLifecycleAndAuth(t *testing.T) {
	buf := logs.NewRingBuffer(50)
	a := &App{
		logBuf: buf,
		cfg:    config.Config{MCP: config.MCPConfig{Enabled: false}},
	}
	t.Cleanup(func() {
		_ = a.StopMCPLoopbackServer()
		mcpHubRegistryMu.Lock()
		delete(mcpHubRegistry, a)
		mcpHubRegistryMu.Unlock()
	})

	// Refuses start when mcpEnabled is false.
	if _, tok, err := a.StartMCPLoopbackServer(""); err == nil || tok != "" {
		t.Fatalf("expected error and empty token when mcpEnabled=false, got tok=%q err=%v", tok, err)
	}
	if st := a.GetMCPHubStatus(); st.Running {
		t.Fatalf("expected hub not running, got %+v", st)
	}

	// Enable MCP and reject invalid mode.
	a.setConfig(config.Config{MCP: config.MCPConfig{Enabled: true}})
	if _, _, err := a.StartMCPLoopbackServer("unsafe-mode"); err == nil {
		t.Fatal("expected unsupported mode to be rejected")
	}

	// Start with empty mode -> defaults to read-only on ephemeral 127.0.0.1 port.
	shell := &ShellAPI{a: a}
	st, token, err := shell.StartMCPLoopbackServer("")
	if err != nil {
		t.Fatalf("StartMCPLoopbackServer: %v", err)
	}
	if !st.Running {
		t.Fatalf("expected running status, got %+v", st)
	}
	if st.Mode != MCPModeReadOnly {
		t.Fatalf("expected default mode %q, got %q", MCPModeReadOnly, st.Mode)
	}
	if !strings.HasPrefix(st.URL, "http://127.0.0.1:") || !strings.HasSuffix(st.URL, "/mcp") {
		t.Fatalf("expected loopback ephemeral /mcp URL, got %q", st.URL)
	}
	if len(token) != mcpHubTokenBytes*2 {
		t.Fatalf("expected %d hex chars token, got %d", mcpHubTokenBytes*2, len(token))
	}
	if st.TokenPreview == "" || strings.Contains(st.TokenPreview, token) {
		t.Fatalf("expected masked token preview, got %q", st.TokenPreview)
	}

	// Double-start rejected while running.
	if _, _, err := shell.StartMCPLoopbackServer(MCPModeReadOnly); err == nil {
		t.Fatal("expected error when starting already-running hub")
	}

	// Unauthenticated request rejected with 401.
	client := &http.Client{Timeout: 5 * time.Second}
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"logs_tail","arguments":{"limit":2}}}`
	req, err := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("unauthenticated request failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %d", resp.StatusCode)
	}

	// Authenticated request succeeds and is audited.
	req, err = http.NewRequest(http.MethodPost, st.URL, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new auth request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("authenticated request failed: %v", err)
	}
	rawResp, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with valid bearer token, got %d: %s", resp.StatusCode, rawResp)
	}

	// Ensure token never leaked into app logs or audit log.
	for _, entry := range buf.Query("all", "all", "", 100) {
		if strings.Contains(entry.Message, token) {
			t.Fatal("ephemeral bearer token leaked into app logs")
		}
	}
	audit := shell.ListMCPAuditLog()
	if len(audit) < 3 {
		t.Fatalf("expected audit entries for start/denied/ok, got %d: %+v", len(audit), audit)
	}
	for _, entry := range audit {
		if strings.Contains(entry.Summary, token) || strings.Contains(entry.Tool, token) {
			t.Fatalf("ephemeral bearer token leaked into audit entry: %+v", entry)
		}
	}

	// Stop clears running flag and token preview.
	if err := shell.StopMCPLoopbackServer(); err != nil {
		t.Fatalf("StopMCPLoopbackServer: %v", err)
	}
	after := shell.GetMCPHubStatus()
	if after.Running || after.URL != "" || after.TokenPreview != "" {
		t.Fatalf("expected stopped hub with cleared url/token, got %+v", after)
	}
}

func TestMCPAuditRingBufferRedactionAndCap(t *testing.T) {
	a := &App{}
	t.Cleanup(func() {
		mcpHubRegistryMu.Lock()
		delete(mcpHubRegistry, a)
		mcpHubRegistryMu.Unlock()
	})
	h := a.mcpHub()
	h.mu.Lock()
	h.token = "secret-bearer-token-999"
	h.mu.Unlock()

	total := maxMCPAuditEntries + 50
	for i := 0; i < total; i++ {
		summary := fmt.Sprintf("event-%d password=super-pw-%d token=secret-bearer-token-999", i, i)
		a.recordMCPAudit("db_query", MCPModeReadOnly, "ok", summary)
	}

	entries := a.ListMCPAuditLog()
	if len(entries) != maxMCPAuditEntries {
		t.Fatalf("expected audit cap %d, got %d", maxMCPAuditEntries, len(entries))
	}
	wantNewest := fmt.Sprintf("event-%d", total-1)
	if !strings.Contains(entries[0].Summary, wantNewest) {
		t.Fatalf("expected newest entry first (%s), got %q", wantNewest, entries[0].Summary)
	}
	if !strings.Contains(entries[len(entries)-1].Summary, "event-50") {
		t.Fatalf("expected oldest retained entry event-50, got %q", entries[len(entries)-1].Summary)
	}
	for _, e := range entries {
		if strings.Contains(e.Summary, "super-pw-") || strings.Contains(e.Summary, "secret-bearer-token-999") {
			t.Fatalf("expected secrets redacted in audit summary, got %q", e.Summary)
		}
		if !strings.Contains(e.Summary, "[REDACTED]") {
			t.Fatalf("expected [REDACTED] marker in audit summary, got %q", e.Summary)
		}
	}
}

func TestMCPResolveWriteApproveRejectAndTimeout(t *testing.T) {
	a := &App{}
	t.Cleanup(func() {
		_ = a.StopMCPLoopbackServer()
		mcpHubRegistryMu.Lock()
		delete(mcpHubRegistry, a)
		mcpHubRegistryMu.Unlock()
	})
	h := a.mcpHub()
	h.mu.Lock()
	h.mode = MCPModeInteractiveWrite
	h.writeTimeout = 150 * time.Millisecond
	h.mu.Unlock()

	shell := &ShellAPI{a: a}

	waitForPending := func() MCPPendingWrite {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if list := shell.ListPendingMCPWrites(); len(list) == 1 {
				return list[0]
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("timed out waiting for pending MCP write")
		return MCPPendingWrite{}
	}

	// Approve flow.
	approveCh := make(chan bool, 1)
	go func() {
		approveCh <- a.requestMCPWriteApproval("demo_write", json.RawMessage(`{"password":"hidden"}`))
	}()
	pw := waitForPending()
	if strings.Contains(pw.ArgsJSON, "hidden") {
		t.Fatalf("expected secret redacted in pending argsJSON, got %s", pw.ArgsJSON)
	}
	if err := shell.ResolveMCPWrite(pw.ID, true); err != nil {
		t.Fatalf("ResolveMCPWrite(approve): %v", err)
	}
	if !<-approveCh {
		t.Fatal("expected approved write to return true")
	}
	// Resolving the same ID again fails.
	if err := shell.ResolveMCPWrite(pw.ID, false); err == nil {
		t.Fatal("expected error resolving already-resolved write")
	}

	// Reject flow.
	rejectCh := make(chan bool, 1)
	go func() {
		rejectCh <- a.requestMCPWriteApproval("demo_write", json.RawMessage(`{"op":"delete"}`))
	}()
	pw2 := waitForPending()
	if err := shell.ResolveMCPWrite(pw2.ID, false); err != nil {
		t.Fatalf("ResolveMCPWrite(reject): %v", err)
	}
	if <-rejectCh {
		t.Fatal("expected rejected write to return false")
	}

	// Timeout flow (fail-closed -> false).
	if a.requestMCPWriteApproval("demo_write", json.RawMessage(`{"op":"slow"}`)) {
		t.Fatal("expected timed-out write approval to fail closed (false)")
	}
	if got := shell.ListPendingMCPWrites(); len(got) != 0 {
		t.Fatalf("expected 0 pending writes after timeout, got %d", len(got))
	}
	audit := shell.ListMCPAuditLog()
	if len(audit) == 0 || audit[0].Status != "timeout" {
		t.Fatalf("expected latest audit entry status timeout, got %+v", audit)
	}
}
