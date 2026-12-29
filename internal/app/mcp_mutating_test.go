package app

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func postMCPJSON(t *testing.T, url, token string, payload any) mcpResponse {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out mcpResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode MCP response: %v", err)
	}
	return out
}

func TestMCPMutatingToolsBlockedInDefaultReadOnlyMode(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)

	status, token, err := a.StartMCPLoopbackServer(MCPModeReadOnly)
	if err != nil {
		t.Fatalf("StartMCPLoopbackServer: %v", err)
	}
	defer func() { _ = a.StopMCPLoopbackServer() }()

	mutatingCalls := []struct {
		name string
		args map[string]any
	}{
		{"service_restart", map[string]any{"serviceId": "nginx"}},
		{"workspace_up", map[string]any{"path": t.TempDir()}},
		{"db_write_query", map[string]any{"connId": "c1", "sql": "INSERT INTO items(name) VALUES ('a')"}},
		{"redis_write_cmd", map[string]any{"connId": "r1", "command": "SET k v"}},
	}

	for _, tc := range mutatingCalls {
		resp := postMCPJSON(t, status.URL, token, map[string]any{
			"jsonrpc": "2.0",
			"id":      tc.name,
			"method":  "tools/call",
			"params":  map[string]any{"name": tc.name, "arguments": tc.args},
		})
		resMap, _ := resp.Result.(map[string]any)
		if resMap["isError"] != true {
			t.Fatalf("expected read-only mode to reject mutating tool %q, got %+v", tc.name, resp)
		}
		raw, _ := json.Marshal(resMap)
		if !strings.Contains(string(raw), "rejects mutating tool") {
			t.Fatalf("expected mutating policy error for %q, got %s", tc.name, raw)
		}
	}
}

func TestMCPInteractiveWriteApproveRejectTimeoutAndGuards(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)

	// Prepare real SQLite target DB for db_write_query tests.
	sqlitePath := filepath.Join(t.TempDir(), "mcp_target.db")
	targetDB, err := store.Open(sqlitePath)
	if err != nil {
		t.Fatalf("open target sqlite: %v", err)
	}
	if _, err := targetDB.SQL().Exec(`CREATE TABLE notes (id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT NOT NULL)`); err != nil {
		t.Fatalf("create notes table: %v", err)
	}
	_ = targetDB.Close()

	devConn := store.DBConnection{ID: "db_dev", Label: "Local SQLite", Engine: "sqlite", FilePath: sqlitePath, Env: "local"}
	if err := a.db.SaveDBConnection(devConn); err != nil {
		t.Fatalf("SaveDBConnection dev: %v", err)
	}
	prodConn := store.DBConnection{ID: "db_prod", Label: "Prod SQLite", Engine: "sqlite", FilePath: sqlitePath, Env: "production"}
	if err := a.db.SaveDBConnection(prodConn); err != nil {
		t.Fatalf("SaveDBConnection prod: %v", err)
	}

	status, token, err := a.StartMCPLoopbackServer(MCPModeInteractiveWrite)
	if err != nil {
		t.Fatalf("StartMCPLoopbackServer: %v", err)
	}
	defer func() { _ = a.StopMCPLoopbackServer() }()

	pendingCh := make(chan MCPPendingWrite, 8)
	unsub := Subscribe(a.MCPBus(), "mcp:write-pending", func(ev MCPPendingWrite) {
		pendingCh <- ev
	})
	defer unsub()

	// 1. Approve flow + EventBus notification + secret redaction.
	done1 := make(chan mcpResponse, 1)
	go func() {
		done1 <- postMCPJSON(t, status.URL, token, map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params": map[string]any{
				"name": "db_write_query",
				"arguments": map[string]any{
					"connId": "db_dev",
					"sql":    "INSERT INTO notes(body) VALUES ('hello password=supersecretvalue123')",
				},
			},
		})
	}()

	select {
	case pending := <-pendingCh:
		if pending.Tool != "db_write_query" {
			t.Fatalf("unexpected pending tool: %+v", pending)
		}
		if strings.Contains(pending.ArgsJSON, "supersecretvalue123") || strings.Contains(pending.ArgsJSON, token) {
			t.Fatalf("expected secret redacted in pending args, got %s", pending.ArgsJSON)
		}
		if err := a.ResolveMCPWrite(pending.ID, true); err != nil {
			t.Fatalf("ResolveMCPWrite(true): %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for mcp:write-pending EventBus event")
	}

	resp1 := <-done1
	res1, _ := resp1.Result.(map[string]any)
	if res1["isError"] == true {
		t.Fatalf("expected approved db_write_query to succeed, got %+v", resp1)
	}

	// 2. Reject flow.
	done2 := make(chan mcpResponse, 1)
	go func() {
		done2 <- postMCPJSON(t, status.URL, token, map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "db_write_query",
				"arguments": map[string]any{"connId": "db_dev", "sql": "INSERT INTO notes(body) VALUES ('rejected')"},
			},
		})
	}()
	pending2 := <-pendingCh
	if err := a.ResolveMCPWrite(pending2.ID, false); err != nil {
		t.Fatalf("ResolveMCPWrite(false): %v", err)
	}
	resp2 := <-done2
	if m, _ := resp2.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected rejected db_write_query to fail, got %+v", resp2)
	}

	// 3. Safe Mode guard (DROP TABLE blocked even after approval) & confirmProd guard.
	done3 := make(chan mcpResponse, 1)
	go func() {
		done3 <- postMCPJSON(t, status.URL, token, map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "db_write_query",
				"arguments": map[string]any{"connId": "db_dev", "sql": "DROP TABLE notes"},
			},
		})
	}()
	pending3 := <-pendingCh
	_ = a.ResolveMCPWrite(pending3.ID, true)
	resp3 := <-done3
	if m, _ := resp3.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected Safe Mode to block DROP TABLE even when approved, got %+v", resp3)
	}

	done4 := make(chan mcpResponse, 1)
	go func() {
		done4 <- postMCPJSON(t, status.URL, token, map[string]any{
			"jsonrpc": "2.0",
			"id":      4,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      "db_write_query",
				"arguments": map[string]any{"connId": "db_prod", "sql": "INSERT INTO notes(body) VALUES ('prod')"},
			},
		})
	}()
	pending4 := <-pendingCh
	_ = a.ResolveMCPWrite(pending4.ID, true)
	resp4 := <-done4
	raw4, _ := json.Marshal(resp4)
	if !strings.Contains(string(raw4), "confirmProd=true") {
		t.Fatalf("expected confirmProd guard on production db_write_query, got %s", raw4)
	}

	// 4. Fail-closed timeout.
	h := a.mcpHub()
	h.mu.Lock()
	h.writeTimeout = 40 * time.Millisecond
	h.mu.Unlock()
	resp5 := postMCPJSON(t, status.URL, token, map[string]any{
		"jsonrpc": "2.0",
		"id":      5,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "redis_write_cmd",
			"arguments": map[string]any{"connId": "r1", "command": "SET a b"},
		},
	})
	if m, _ := resp5.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected timed-out write approval to fail closed, got %+v", resp5)
	}
	audit := a.ListMCPAuditLog()
	foundTimeout := false
	for _, entry := range audit {
		if entry.Status == "timeout" {
			foundTimeout = true
		}
		if strings.Contains(entry.Summary, token) || strings.Contains(entry.Summary, "supersecretvalue123") {
			t.Fatalf("audit leaked secret: %+v", entry)
		}
	}
	if !foundTimeout {
		t.Fatalf("expected timeout audit entry, got %+v", audit)
	}
}

func TestStartMCPLoopbackServerPinnedPort(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)

	if _, _, err := a.StartMCPLoopbackServerOnPort(MCPModeReadOnly, -1); err == nil {
		t.Fatal("expected negative port rejected")
	}
	if _, _, err := a.StartMCPLoopbackServerOnPort(MCPModeReadOnly, 70000); err == nil {
		t.Fatal("expected out-of-range port rejected")
	}

	// Pick a currently free ephemeral loopback port, release it, then pin to it.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	freePort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	st, tok, err := a.StartMCPLoopbackServerOnPort(MCPModeReadOnly, freePort)
	if err != nil {
		t.Fatalf("StartMCPLoopbackServerOnPort(%d): %v", freePort, err)
	}
	defer func() { _ = a.StopMCPLoopbackServer() }()
	if !st.Running || st.Port != freePort || tok == "" || !strings.HasPrefix(st.URL, "http://127.0.0.1:") {
		t.Fatalf("unexpected pinned MCP hub status: %+v", st)
	}
}
