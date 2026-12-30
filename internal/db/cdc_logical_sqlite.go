package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"time"
)

const sqliteCDCLogTable = "_dev0_cdc_log"

// SQLiteWALState captures SQLite WAL journal state and sidecar metadata.
type SQLiteWALState struct {
	JournalMode  string `json:"journalMode"`
	DataVersion  int64  `json:"dataVersion"`
	WALPath      string `json:"walPath,omitempty"`
	WALExists    bool   `json:"walExists"`
	WALSizeBytes int64  `json:"walSizeBytes,omitempty"`
	WALModTimeMs int64  `json:"walModTimeMs,omitempty"`
}

// InspectSQLiteWALState reads journal_mode, data_version, and optional -wal sidecar stats.
func InspectSQLiteWALState(ctx context.Context, handle *sql.DB, dbFilePath string) (SQLiteWALState, error) {
	if handle == nil {
		return SQLiteWALState{}, fmt.Errorf("sqlite handle is required")
	}
	var st SQLiteWALState
	if err := handle.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&st.JournalMode); err != nil {
		return st, fmt.Errorf("read sqlite journal_mode: %w", err)
	}
	st.JournalMode = strings.ToLower(strings.TrimSpace(st.JournalMode))
	if err := handle.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&st.DataVersion); err != nil {
		return st, fmt.Errorf("read sqlite data_version: %w", err)
	}
	if p := strings.TrimSpace(dbFilePath); p != "" && p != ":memory:" {
		walPath := p + "-wal"
		st.WALPath = walPath
		if info, err := os.Stat(walPath); err == nil {
			st.WALExists = true
			st.WALSizeBytes = info.Size()
			st.WALModTimeMs = info.ModTime().UnixMilli()
		}
	}
	return st, nil
}

func sqliteCDCTriggerName(table, suffix string) string {
	sanitized := sanitizeAnalyticsIdent(table, "tbl")
	if len(sanitized) > 40 {
		sanitized = sanitized[:40]
	}
	return fmt.Sprintf("_dev0_cdc_%s_%s", sanitized, suffix)
}

// EnsureSQLiteCDCTriggers installs the local _dev0_cdc_log table and AFTER INSERT/UPDATE/DELETE
// triggers for table. Read-only / permission errors are wrapped with ErrCDCPrivilegeDenied so
// callers can fall back seamlessly to polling CDC.
func EnsureSQLiteCDCTriggers(ctx context.Context, handle *sql.DB, table, pkColumn string) error {
	if handle == nil {
		return fmt.Errorf("sqlite handle is required")
	}
	qTbl, err := quoteTableIdent("sqlite", strings.TrimSpace(table))
	if err != nil {
		return fmt.Errorf("invalid sqlite CDC table %q: %w", table, err)
	}
	newPK := "CAST(NEW.rowid AS TEXT)"
	oldPK := "CAST(OLD.rowid AS TEXT)"
	if pk := strings.TrimSpace(pkColumn); pk != "" {
		qPK, err := quoteIdent("sqlite", pk)
		if err != nil {
			return fmt.Errorf("invalid sqlite CDC pk column %q: %w", pk, err)
		}
		newPK = "CAST(NEW." + qPK + " AS TEXT)"
		oldPK = "CAST(OLD." + qPK + " AS TEXT)"
	}

	createLog := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS "%s" (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		tbl TEXT NOT NULL,
		op TEXT NOT NULL,
		pk TEXT,
		captured_at_ms INTEGER NOT NULL
	)`, sqliteCDCLogTable)
	if _, err := handle.ExecContext(ctx, createLog); err != nil {
		if IsCDCPrivilegeError(err) {
			return fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, err)
		}
		return fmt.Errorf("create sqlite CDC log table: %w", err)
	}

	litTbl := "'" + strings.ReplaceAll(strings.TrimSpace(table), "'", "''") + "'"
	tsExpr := "CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER)"
	stmts := []string{
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS "%s" AFTER INSERT ON %s BEGIN INSERT INTO "%s" (tbl, op, pk, captured_at_ms) VALUES (%s, 'insert', %s, %s); END`,
			sqliteCDCTriggerName(table, "ins"), qTbl, sqliteCDCLogTable, litTbl, newPK, tsExpr),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS "%s" AFTER UPDATE ON %s BEGIN INSERT INTO "%s" (tbl, op, pk, captured_at_ms) VALUES (%s, 'update', %s, %s); END`,
			sqliteCDCTriggerName(table, "upd"), qTbl, sqliteCDCLogTable, litTbl, newPK, tsExpr),
		fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS "%s" AFTER DELETE ON %s BEGIN INSERT INTO "%s" (tbl, op, pk, captured_at_ms) VALUES (%s, 'delete', %s, %s); END`,
			sqliteCDCTriggerName(table, "del"), qTbl, sqliteCDCLogTable, litTbl, oldPK, tsExpr),
	}
	for _, stmt := range stmts {
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			if IsCDCPrivilegeError(err) {
				return fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, err)
			}
			return fmt.Errorf("create sqlite CDC trigger: %w", err)
		}
	}
	return nil
}

// DropSQLiteCDCTriggers removes the AFTER INSERT/UPDATE/DELETE CDC triggers installed for table.
func DropSQLiteCDCTriggers(ctx context.Context, handle *sql.DB, table string) error {
	if handle == nil {
		return fmt.Errorf("sqlite handle is required")
	}
	for _, suffix := range []string{"ins", "upd", "del"} {
		stmt := fmt.Sprintf(`DROP TRIGGER IF EXISTS "%s"`, sqliteCDCTriggerName(table, suffix))
		if _, err := handle.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("drop sqlite CDC trigger %s: %w", suffix, err)
		}
	}
	return nil
}

// PollSQLiteCDCTriggers fetches new trigger-captured events with id > afterID for table,
// optionally hydrating current row values (redacted when redact is true).
func PollSQLiteCDCTriggers(
	ctx context.Context,
	handle *sql.DB,
	table, pkColumn string,
	afterID int64,
	limit int,
	redact bool,
) ([]CDCEvent, int64, error) {
	if handle == nil {
		return nil, afterID, fmt.Errorf("sqlite handle is required")
	}
	if limit <= 0 || limit > maxCDCSnapshotRows {
		limit = defaultCDCBatchSize
	}
	q := fmt.Sprintf(`SELECT id, tbl, op, COALESCE(pk, ''), captured_at_ms FROM "%s" WHERE id > ? AND tbl = ? ORDER BY id ASC LIMIT ?`, sqliteCDCLogTable)
	rows, err := handle.QueryContext(ctx, q, afterID, strings.TrimSpace(table), limit)
	if err != nil {
		if IsCDCPrivilegeError(err) {
			return nil, afterID, fmt.Errorf("%w: %w", ErrCDCPrivilegeDenied, err)
		}
		return nil, afterID, err
	}
	defer func() { _ = rows.Close() }()
	type rawEntry struct {
		id   int64
		tbl  string
		op   string
		pk   string
		tsMs int64
	}
	entries := make([]rawEntry, 0)
	nextID := afterID
	for rows.Next() {
		var e rawEntry
		if err := rows.Scan(&e.id, &e.tbl, &e.op, &e.pk, &e.tsMs); err != nil {
			return nil, nextID, err
		}
		if e.id > nextID {
			nextID = e.id
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, nextID, err
	}

	events := make([]CDCEvent, 0, len(entries))
	for _, e := range entries {
		ev := CDCEvent{
			ID:           fmt.Sprintf("sqlite-trig-%d", e.id),
			Seq:          uint64(e.id), //nolint:gosec // AUTOINCREMENT id >= 1
			Engine:       "sqlite",
			Table:        e.tbl,
			Op:           e.op,
			PK:           e.pk,
			CapturedAtMs: e.tsMs,
			Source:       "sqlite_trigger",
		}
		if ev.CapturedAtMs <= 0 {
			ev.CapturedAtMs = time.Now().UnixMilli()
		}
		if e.op != "delete" && e.pk != "" {
			if row, herr := hydrateSQLiteRowByPK(ctx, handle, table, pkColumn, e.pk, redact); herr == nil && row != nil {
				ev.Row = row
			}
		}
		events = append(events, ev)
	}
	return events, nextID, nil
}

func hydrateSQLiteRowByPK(ctx context.Context, handle *sql.DB, table, pkColumn, pk string, redact bool) (map[string]any, error) {
	qTbl, err := quoteTableIdent("sqlite", strings.TrimSpace(table))
	if err != nil {
		return nil, err
	}
	whereCol := "rowid"
	if p := strings.TrimSpace(pkColumn); p != "" {
		whereCol, err = quoteIdent("sqlite", p)
		if err != nil {
			return nil, err
		}
	}
	q := fmt.Sprintf("SELECT * FROM %s WHERE %s = ? LIMIT 1", qTbl, whereCol)
	rows, err := handle.QueryContext(ctx, q, pk)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil || !rows.Next() {
		return nil, err
	}
	m, err := scanCDCRowMap(rows, cols)
	if err != nil {
		return nil, err
	}
	if redact {
		m = redactCDCRow(m)
	}
	return m, nil
}
