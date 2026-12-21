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

	// Reject GET on loopback
	req = httptest.NewRequest(http.MethodGet, "/mcp", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for GET, got %d", rec.Code)
	}

	// Reject missing token
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for missing token, got %d", rec.Code)
	}

	// Reject bad token
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad token, got %d", rec.Code)
	}

	// Reject empty configured token even with empty Bearer header
	emptyHandler := a.NewMCPLoopbackHandler("")
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer ")
	rec = httptest.NewRecorder()
	emptyHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when handler configured with empty token, got %d", rec.Code)
	}

	// Reject oversized body (> 1 MiB)
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"pad":"` + strings.Repeat("a", maxMCPHTTPBodyBytes+10) + `"}}`
	req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(big))
	req.RemoteAddr = "127.0.0.1:54321"
	req.Header.Set("Authorization", "Bearer "+secretToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >1 MiB body, got %d", rec.Code)
	}

	// Accept valid IPv4 loopback POST with Bearer token
	for _, remote := range []string{"127.0.0.1:54321", "[::1]:54321"} {
		req = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(validBody))
		req.RemoteAddr = remote
		req.Header.Set("Authorization", "Bearer "+secretToken)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			body, _ := io.ReadAll(rec.Body)
			t.Fatalf("expected 200 for %s, got %d: %s", remote, rec.Code, body)
		}
		var resp mcpResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode response for %s: %v", remote, err)
		}
		if resp.Error != nil {
			t.Fatalf("unexpected JSON-RPC error for %s: %+v", remote, resp.Error)
		}
	}

	// Verify token was never written to log ring buffer
	for _, entry := range a.logBuf.Query("all", "all", "", 50) {
		if strings.Contains(entry.Message, secretToken) {
			t.Fatal("MCP loopback bearer token leaked into logs")
		}
	}
}
