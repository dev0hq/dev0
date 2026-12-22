package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const maxMCPAuditRingRows = 1000

// ErrMCPNoGUIApprover is returned immediately when interactive-write is invoked in headless mode
// without a connected GUI approver (fail-closed instead of blocking until timeout).
var ErrMCPNoGUIApprover = errors.New("mcp interactive-write blocked: no GUI approver connected (headless mode fails closed)")

func mcpAuditMigrations() []store.Migration {
	return []store.Migration{
		{
			Version: 1,
			DDL: `CREATE TABLE IF NOT EXISTS mcp_audit_log (
				seq INTEGER PRIMARY KEY AUTOINCREMENT,
				id TEXT NOT NULL UNIQUE,
				time TEXT NOT NULL,
				tool TEXT NOT NULL,
				mode TEXT NOT NULL,
				status TEXT NOT NULL,
				summary TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_mcp_audit_log_seq ON mcp_audit_log(seq DESC);`,
		},
	}
}

func ensureMCPAuditTable(db *store.DB) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	return db.ApplyModuleMigrations("mcp", mcpAuditMigrations())
}

// persistMCPAuditEntrySQL redacts entry via store.Redact before inserting into SQLite and trims
// the mcp_audit_log table to a 1,000-row capped ring.
func persistMCPAuditEntrySQL(db *store.DB, entry MCPAuditEntry) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	if err := ensureMCPAuditTable(db); err != nil {
		return fmt.Errorf("apply mcp audit migration: %w", err)
	}
	tool := store.Redact(strings.TrimSpace(entry.Tool))
	mode := strings.TrimSpace(entry.Mode)
	if mode == "" {
		mode = MCPModeReadOnly
	}
	status := strings.TrimSpace(entry.Status)
	summary := truncateMCPSummary(store.Redact(strings.TrimSpace(entry.Summary)))

	sqlDB := db.SQL()
	if _, err := sqlDB.Exec(
		`INSERT OR REPLACE INTO mcp_audit_log (id, time, tool, mode, status, summary)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.Time, tool, mode, status, summary,
	); err != nil {
		return fmt.Errorf("insert mcp audit entry: %w", err)
	}
	if _, err := sqlDB.Exec(
		`DELETE FROM mcp_audit_log WHERE seq NOT IN (
			SELECT seq FROM mcp_audit_log ORDER BY seq DESC LIMIT ?
		)`,
		maxMCPAuditRingRows,
	); err != nil {
		return fmt.Errorf("trim mcp audit ring: %w", err)
	}
	return nil
}

// loadMCPAuditEntriesSQL hydrates up to limit recent redacted audit entries in oldest-to-newest order.
func loadMCPAuditEntriesSQL(db *store.DB, limit int) ([]MCPAuditEntry, error) {
	if db == nil || db.SQL() == nil {
		return nil, nil
	}
	if err := ensureMCPAuditTable(db); err != nil {
		return nil, fmt.Errorf("apply mcp audit migration: %w", err)
	}
	if limit <= 0 || limit > maxMCPAuditRingRows {
		limit = maxMCPAuditRingRows
	}
	rows, err := db.SQL().Query(
		`SELECT id, time, tool, mode, status, summary FROM (
			SELECT seq, id, time, tool, mode, status, summary
			FROM mcp_audit_log
			ORDER BY seq DESC
			LIMIT ?
		) ORDER BY seq ASC`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("query mcp audit log: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]MCPAuditEntry, 0)
	for rows.Next() {
		var e MCPAuditEntry
		if err := rows.Scan(&e.ID, &e.Time, &e.Tool, &e.Mode, &e.Status, &e.Summary); err != nil {
			return nil, fmt.Errorf("scan mcp audit entry: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *App) hydrateMCPAudit(h *mcpHubState) {
	if a == nil || h == nil || a.db == nil {
		return
	}
	h.mu.Lock()
	already := h.auditHydrated
	h.mu.Unlock()
	if already {
		return
	}
	entries, err := loadMCPAuditEntriesSQL(a.db, maxMCPAuditEntries)
	h.mu.Lock()
	if !h.auditHydrated {
		h.auditHydrated = true
		if err == nil && len(entries) > 0 {
			merged := append(entries, h.audit...)
			if len(merged) > maxMCPAuditEntries {
				merged = merged[len(merged)-maxMCPAuditEntries:]
			}
			h.audit = merged
		}
	}
	h.mu.Unlock()
}

func (a *App) persistMCPAudit(entry MCPAuditEntry) {
	if a == nil || a.db == nil {
		return
	}
	_ = persistMCPAuditEntrySQL(a.db, entry)
}

// SetMCPApproverConnected explicitly overrides whether a GUI approver is attached (used by daemon/tests).
func (a *App) SetMCPApproverConnected(connected bool) {
	h := a.mcpHub()
	if h == nil {
		return
	}
	v := connected
	h.mu.Lock()
	h.approverOverride = &v
	h.mu.Unlock()
}

// hasMCPApproverLocked reports whether a GUI window or mcp:write-pending subscriber is attached.
// Caller MUST hold h.mu when h != nil.
func (a *App) hasMCPApproverLocked(h *mcpHubState) bool {
	if a == nil {
		return false
	}
	if h != nil && h.approverOverride != nil {
		return *h.approverOverride
	}
	if w, win := a.getWails(); w != nil && win != nil {
		return true
	}
	var bus *EventBus
	if a.host != nil {
		a.host.mu.RLock()
		bus = a.host.deps.Bus
		a.host.mu.RUnlock()
	}
	if bus == nil && h != nil {
		bus = h.bus
	}
	if bus != nil {
		bus.mu.RLock()
		n := len(bus.subs["mcp:write-pending"])
		bus.mu.RUnlock()
		if n > 0 {
			return true
		}
	}
	return false
}

// HasMCPApprover reports whether a live GUI window or mcp:write-pending subscriber is connected
// to approve interactive-write calls. Returns false in headless mode so interactive-write fails closed.
func (a *App) HasMCPApprover() bool {
	if a == nil {
		return false
	}
	h := a.existingMCPHub()
	if h != nil {
		h.mu.Lock()
		ok := a.hasMCPApproverLocked(h)
		h.mu.Unlock()
		return ok
	}
	return a.hasMCPApproverLocked(nil)
}
