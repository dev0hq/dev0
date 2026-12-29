package app

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestMCPAuditLogSQLitePersistenceRedactionRingAndHydration(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "mcp_audit.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	// Verify ApplyModuleMigrations("mcp", ...) creates mcp_audit_log cleanly and idempotently.
	if err := ensureMCPAuditTable(db); err != nil {
		t.Fatalf("ensureMCPAuditTable: %v", err)
	}
	if err := ensureMCPAuditTable(db); err != nil {
		t.Fatalf("ensureMCPAuditTable idempotent: %v", err)
	}

	// Instance 1 records a redacted entry containing secrets.
	app1 := &App{db: db}
	app1.recordMCPAudit("db_write_query", MCPModeInteractiveWrite, "ok", "executed with password=topsecretpassword999 token=ghp_123456789012345678901234")

	// Verify zero plaintext secret ever reached SQLite.
	var storedSummary string
	if err := db.SQL().QueryRow(`SELECT summary FROM mcp_audit_log ORDER BY seq DESC LIMIT 1`).Scan(&storedSummary); err != nil {
		t.Fatalf("query mcp_audit_log: %v", err)
	}
	if strings.Contains(storedSummary, "topsecretpassword999") || strings.Contains(storedSummary, "ghp_123456789012345678901234") {
		t.Fatalf("expected secret redacted before SQLite insert, got %q", storedSummary)
	}
	if !strings.Contains(storedSummary, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] marker in SQLite audit summary, got %q", storedSummary)
	}

	// Simulate restart: brand-new App backed by the same SQLite DB hydrates audit entries automatically.
	app2 := &App{db: db}
	hydrated := app2.ListMCPAuditLog()
	if len(hydrated) != 1 || hydrated[0].Tool != "db_write_query" || !strings.Contains(hydrated[0].Summary, "[REDACTED]") {
		t.Fatalf("expected hydrated audit log after restart, got %+v", hydrated)
	}

	// Verify 1,000-row ring cap on SQLite table.
	for i := 0; i < 1025; i++ {
		if err := persistMCPAuditEntrySQL(db, MCPAuditEntry{
			ID:      fmt.Sprintf("ring-%04d", i),
			Time:    time.Now().UTC().Format(time.RFC3339),
			Tool:    "logs_tail",
			Mode:    MCPModeReadOnly,
			Status:  "ok",
			Summary: fmt.Sprintf("entry %d", i),
		}); err != nil {
			t.Fatalf("persistMCPAuditEntrySQL %d: %v", i, err)
		}
	}
	var count int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM mcp_audit_log`).Scan(&count); err != nil {
		t.Fatalf("count mcp_audit_log: %v", err)
	}
	if count != maxMCPAuditRingRows {
		t.Fatalf("expected SQLite audit ring capped at %d rows, got %d", maxMCPAuditRingRows, count)
	}
	app3 := &App{db: db}
	all := app3.ListMCPAuditLog()
	if len(all) != maxMCPAuditRingRows {
		t.Fatalf("expected hydrated ring of %d entries, got %d", maxMCPAuditRingRows, len(all))
	}
	if all[0].ID != "ring-1024" {
		t.Fatalf("expected newest entry ring-1024 first, got %q", all[0].ID)
	}
}

func TestMCPInteractiveWriteFailsClosedWhenHeadlessNoGUIApprover(t *testing.T) {
	a, _ := newTestApp(t)
	cfg := a.getConfig()
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
	a.setConfig(cfg)

	// No Wails window attached AND no mcp:write-pending subscriber -> headless mode.
	if a.HasMCPApprover() {
		t.Fatal("expected HasMCPApprover() == false in headless test App")
	}

	status, token, err := a.StartMCPLoopbackServer(MCPModeInteractiveWrite)
	if err != nil {
		t.Fatalf("StartMCPLoopbackServer: %v", err)
	}
	defer func() { _ = a.StopMCPLoopbackServer() }()
	if status.ApproverConnected {
		t.Fatalf("expected status.ApproverConnected == false in headless mode, got %+v", status)
	}

	// Mutating call MUST fail closed immediately (< 1s, never waiting 60s) with clear error.
	start := time.Now()
	resp := postMCPJSON(t, status.URL, token, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "service_restart",
			"arguments": map[string]any{"serviceId": "nginx"},
		},
	})
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("headless interactive-write waited too long (%v); must fail closed immediately", elapsed)
	}
	resMap, _ := resp.Result.(map[string]any)
	if resMap["isError"] != true {
		t.Fatalf("expected headless interactive-write to return error, got %+v", resp)
	}
	raw, _ := json.Marshal(resMap)
	if !strings.Contains(strings.ToLower(string(raw)), "no gui approver") {
		t.Fatalf("expected clear 'no GUI approver' error message, got %s", string(raw))
	}

	// Confirm the denial was persisted to SQLite audit log.
	var deniedCount int
	if err := a.db.SQL().QueryRow(`SELECT COUNT(*) FROM mcp_audit_log WHERE status = 'denied' AND summary LIKE '%no GUI approver%'`).Scan(&deniedCount); err != nil {
		t.Fatalf("query headless denial audit row: %v", err)
	}
	if deniedCount == 0 {
		t.Fatal("expected headless fail-closed denial persisted in mcp_audit_log")
	}
}
