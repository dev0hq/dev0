package main

import (
	"context"
	"encoding/json"
	"path/filepath"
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
	if len(b.ListTools()) != 23 {
		t.Fatalf("expected 23 canonical tools in dev0d backend, got %d", len(b.ListTools()))
	}
	if len(b.ListResources()) != 6 {
		t.Fatalf("expected 6 canonical resources in dev0d backend, got %d", len(b.ListResources()))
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
}
