package app

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestMCPPolicySessionRulesNonProdAndFailClosedGuards(t *testing.T) {
	a, _ := newTestApp(t)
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
