package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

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
