package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

const maxMCPAuditRingRows = 1000

// ErrMCPNoGUIApprover is returned immediately when interactive-write is invoked in headless mode
// without a connected GUI approver (fail-closed instead of blocking until timeout).
var ErrMCPNoGUIApprover = daemon.ErrMCPNoGUIApprover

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
	if _, err := sqlDB.ExecContext(context.Background(),
		`INSERT OR REPLACE INTO mcp_audit_log (id, time, tool, mode, status, summary)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.Time, tool, mode, status, summary,
	); err != nil {
		return fmt.Errorf("insert mcp audit entry: %w", err)
	}
	if _, err := sqlDB.ExecContext(context.Background(),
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
	rows, err := db.SQL().QueryContext(context.Background(),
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

// MCPAuditQuery specifies filter and pagination parameters for SQLite MCP audit queries.
type MCPAuditQuery struct {
	Tool   string `json:"tool,omitempty"`
	Mode   string `json:"mode,omitempty"`
	Status string `json:"status,omitempty"`
	Query  string `json:"query,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Offset int    `json:"offset,omitempty"`
}

// MCPAuditPage returns a bounded, redacted page of MCP audit entries in newest-first order.
type MCPAuditPage struct {
	Entries []MCPAuditEntry `json:"entries"`
	Total   int             `json:"total"`
	Limit   int             `json:"limit"`
	Offset  int             `json:"offset"`
	HasMore bool            `json:"hasMore"`
}

const defaultMCPAuditPageLimit = 100

func normalizeMCPAuditQuery(q MCPAuditQuery) MCPAuditQuery {
	q.Tool = strings.TrimSpace(q.Tool)
	q.Mode = strings.TrimSpace(q.Mode)
	q.Status = strings.TrimSpace(q.Status)
	if strings.EqualFold(q.Status, "all") {
		q.Status = ""
	}
	if strings.EqualFold(q.Mode, "all") {
		q.Mode = ""
	}
	q.Query = strings.ToLower(strings.TrimSpace(q.Query))
	if q.Limit <= 0 {
		q.Limit = defaultMCPAuditPageLimit
	}
	if q.Limit > maxMCPAuditRingRows {
		q.Limit = maxMCPAuditRingRows
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	return q
}

func redactMCPAuditEntry(e MCPAuditEntry, token string) MCPAuditEntry {
	return MCPAuditEntry{
		ID:      scrubMCPSecret(e.ID, token),
		Time:    scrubMCPSecret(e.Time, token),
		Tool:    scrubMCPSecret(e.Tool, token),
		Mode:    scrubMCPSecret(e.Mode, token),
		Status:  scrubMCPSecret(e.Status, token),
		Summary: scrubMCPSecret(e.Summary, token),
	}
}

func matchesMCPAuditFilter(e MCPAuditEntry, q MCPAuditQuery) bool {
	if q.Tool != "" && !strings.EqualFold(e.Tool, q.Tool) {
		return false
	}
	if q.Mode != "" && !strings.EqualFold(e.Mode, q.Mode) {
		return false
	}
	if q.Status != "" && !strings.EqualFold(e.Status, q.Status) {
		return false
	}
	if q.Query != "" {
		hay := strings.ToLower(e.Tool + " " + e.Mode + " " + e.Status + " " + e.Summary)
		if !strings.Contains(hay, q.Query) {
			return false
		}
	}
	return true
}

// queryMCPAuditEntriesSQL returns a filtered, paginated view over the capped 1,000-row SQLite
// mcp_audit_log ring in newest-first order, re-redacting returned fields as defense in depth.
func queryMCPAuditEntriesSQL(db *store.DB, q MCPAuditQuery) (MCPAuditPage, error) {
	q = normalizeMCPAuditQuery(q)
	if db == nil || db.SQL() == nil {
		return MCPAuditPage{Entries: []MCPAuditEntry{}, Limit: q.Limit, Offset: q.Offset}, nil
	}
	if err := ensureMCPAuditTable(db); err != nil {
		return MCPAuditPage{}, fmt.Errorf("apply mcp audit migration: %w", err)
	}
	var conds []string
	var args []any
	if q.Tool != "" {
		conds = append(conds, "LOWER(tool) = LOWER(?)")
		args = append(args, q.Tool)
	}
	if q.Mode != "" {
		conds = append(conds, "LOWER(mode) = LOWER(?)")
		args = append(args, q.Mode)
	}
	if q.Status != "" {
		conds = append(conds, "LOWER(status) = LOWER(?)")
		args = append(args, q.Status)
	}
	if q.Query != "" {
		conds = append(conds, "INSTR(LOWER(tool || ' ' || mode || ' ' || status || ' ' || summary), ?) > 0")
		args = append(args, q.Query)
	}
	where := ""
	if len(conds) > 0 {
		where = " WHERE " + strings.Join(conds, " AND ")
	}
	// Restrict scans strictly to the newest maxMCPAuditRingRows ring window.
	ringCTE := "WITH ring AS (SELECT seq, id, time, tool, mode, status, summary FROM mcp_audit_log ORDER BY seq DESC LIMIT ?)"
	countArgs := append([]any{maxMCPAuditRingRows}, args...)
	var total int
	if err := db.SQL().QueryRowContext(context.Background(), ringCTE+" SELECT COUNT(*) FROM ring"+where, countArgs...).Scan(&total); err != nil {
		return MCPAuditPage{}, fmt.Errorf("count mcp audit log: %w", err)
	}
	pageArgs := append(append([]any{maxMCPAuditRingRows}, args...), q.Limit, q.Offset)
	rows, err := db.SQL().QueryContext(context.Background(), ringCTE+" SELECT id, time, tool, mode, status, summary FROM ring"+where+" ORDER BY seq DESC LIMIT ? OFFSET ?", pageArgs...)
	if err != nil {
		return MCPAuditPage{}, fmt.Errorf("query mcp audit log page: %w", err)
	}
	defer func() { _ = rows.Close() }()

	entries := make([]MCPAuditEntry, 0, min(q.Limit, max(total-q.Offset, 0)))
	for rows.Next() {
		var e MCPAuditEntry
		if err := rows.Scan(&e.ID, &e.Time, &e.Tool, &e.Mode, &e.Status, &e.Summary); err != nil {
			return MCPAuditPage{}, fmt.Errorf("scan mcp audit entry: %w", err)
		}
		entries = append(entries, redactMCPAuditEntry(e, ""))
	}
	if err := rows.Err(); err != nil {
		return MCPAuditPage{}, err
	}
	return MCPAuditPage{
		Entries: entries,
		Total:   total,
		Limit:   q.Limit,
		Offset:  q.Offset,
		HasMore: q.Offset+len(entries) < total,
	}, nil
}

// QueryMCPAuditLog returns a filtered, paginated page from the capped 1,000-row MCP audit ring,
// scrubbed with store.Redact and the active in-memory MCP bearer token.
func (a *App) QueryMCPAuditLog(q MCPAuditQuery) (MCPAuditPage, error) {
	norm := normalizeMCPAuditQuery(q)
	if a == nil {
		return MCPAuditPage{Entries: []MCPAuditEntry{}, Limit: norm.Limit, Offset: norm.Offset}, nil
	}
	token := ""
	if h := a.existingMCPHub(); h != nil {
		h.mu.Lock()
		token = h.token
		h.mu.Unlock()
	}
	if a.db != nil && a.db.SQL() != nil {
		page, err := queryMCPAuditEntriesSQL(a.db, norm)
		if err != nil {
			return MCPAuditPage{}, err
		}
		for i := range page.Entries {
			page.Entries[i] = redactMCPAuditEntry(page.Entries[i], token)
		}
		return page, nil
	}
	all := a.ListMCPAuditLog()
	matched := make([]MCPAuditEntry, 0)
	for _, e := range all {
		sc := redactMCPAuditEntry(e, token)
		if matchesMCPAuditFilter(sc, norm) {
			matched = append(matched, sc)
		}
	}
	total := len(matched)
	if norm.Offset >= total {
		return MCPAuditPage{Entries: []MCPAuditEntry{}, Total: total, Limit: norm.Limit, Offset: norm.Offset}, nil
	}
	end := min(norm.Offset+norm.Limit, total)
	return MCPAuditPage{
		Entries: matched[norm.Offset:end],
		Total:   total,
		Limit:   norm.Limit,
		Offset:  norm.Offset,
		HasMore: end < total,
	}, nil
}

// QueryMCPAuditLog returns a filtered, paginated page of redacted MCP audit entries (exposed on ShellAPI).
func (s *ShellAPI) QueryMCPAuditLog(q MCPAuditQuery) (MCPAuditPage, error) {
	return s.a.QueryMCPAuditLog(q)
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
