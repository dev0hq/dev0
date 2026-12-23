package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultDataDiffMaxRows = 1000
	hardCapDataDiffMaxRows = 5000
)

// DataDiffOptions configures a bounded primary-key row diff between two tables.
type DataDiffOptions struct {
	SourceDatabase string   `json:"sourceDatabase,omitempty"`
	TargetDatabase string   `json:"targetDatabase,omitempty"`
	Table          string   `json:"table"`
	KeyColumns     []string `json:"keyColumns,omitempty"`
	MaxRows        int      `json:"maxRows,omitempty"`
}

// DataDiffRowChange describes a row present on both sides with differing non-key values.
type DataDiffRowChange struct {
	Key         map[string]any `json:"key"`
	Before      map[string]any `json:"before"`
	After       map[string]any `json:"after"`
	ChangedCols []string       `json:"changedCols"`
}

// DataDiffSummary counts added, removed, changed, and unchanged rows in a diff.
type DataDiffSummary struct {
	Added     int `json:"added"`
	Removed   int `json:"removed"`
	Changed   int `json:"changed"`
	Unchanged int `json:"unchanged"`
}

// DataDiffResult holds row-level differences and SQL statements to sync target to match source.
type DataDiffResult struct {
	Table       string              `json:"table"`
	KeyColumns  []string            `json:"keyColumns"`
	Columns     []string            `json:"columns"`
	AddedRows   []map[string]any    `json:"addedRows"`
	RemovedRows []map[string]any    `json:"removedRows"`
	ChangedRows []DataDiffRowChange `json:"changedRows"`
	Summary     DataDiffSummary     `json:"summary"`
	SyncSQL     []string            `json:"syncSql"`
	Truncated   bool                `json:"truncated,omitempty"`
}

func normalizeDataDiffMaxRows(n int) int {
	if n <= 0 {
		return defaultDataDiffMaxRows
	}
	if n > hardCapDataDiffMaxRows {
		return hardCapDataDiffMaxRows
	}
	return n
}

func normalizeDiffCell(v any) any {
	switch val := v.(type) {
	case nil:
		return nil
	case []byte:
		if utf8.Valid(val) {
			return string(val)
		}
		return "0x" + hex.EncodeToString(val)
	case time.Time:
		return val.UTC().Format(time.RFC3339Nano)
	default:
		return val
	}
}

func canonicalDiffKey(keyCols []string, row map[string]any) (string, error) {
	parts := make([]any, len(keyCols))
	for i, k := range keyCols {
		parts[i] = canonicalDiffValue(row[k])
	}
	raw, err := json.Marshal(parts)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func canonicalDiffValue(v any) any {
	nv := normalizeDiffCell(v)
	switch val := nv.(type) {
	case nil, bool, string:
		return val
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("n:%d", val)
	case float32, float64:
		return fmt.Sprintf("f:%g", val)
	default:
		return fmt.Sprint(val)
	}
}

func diffValuesEqual(a, b any) bool {
	na := normalizeDiffCell(a)
	nb := normalizeDiffCell(b)
	if na == nil && nb == nil {
		return true
	}
	if na == nil || nb == nil {
		return false
	}
	if ba, ok := na.([]byte); ok {
		if bb, ok2 := nb.([]byte); ok2 {
			return bytes.Equal(ba, bb)
		}
	}
	return canonicalDiffValue(na) == canonicalDiffValue(nb)
}

func fetchRowsForDiff(ctx context.Context, handle *sql.DB, engine, table string, keyCols []string, limit int) ([]string, []map[string]any, bool, error) {
	qTbl, err := quoteTableIdent(engine, table)
	if err != nil {
		return nil, nil, false, err
	}
	orderCols := make([]string, 0, len(keyCols))
	for _, k := range keyCols {
		qk, qerr := quoteIdent(engine, k)
		if qerr != nil {
			return nil, nil, false, qerr
		}
		orderCols = append(orderCols, qk)
	}
	fetchLimit := limit + 1
	var stmt string
	if isMSSQL(engine) {
		stmt = fmt.Sprintf("SELECT TOP (%d) * FROM %s ORDER BY %s", fetchLimit, qTbl, strings.Join(orderCols, ", "))
	} else {
		stmt = fmt.Sprintf("SELECT * FROM %s ORDER BY %s LIMIT %d", qTbl, strings.Join(orderCols, ", "), fetchLimit)
	}
	rows, err := handle.QueryContext(ctx, stmt)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, false, err
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}

	out := make([]map[string]any, 0)
	truncated := false
	for rows.Next() {
		if len(out) >= limit {
			truncated = true
			break
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, nil, false, err
		}
		rec := make(map[string]any, len(cols))
		for i, c := range cols {
			rec[c] = normalizeDiffCell(raw[i])
		}
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	return cols, out, truncated, nil
}

func resolveDiffKeyColumns(ctx context.Context, srcHandle, tgtHandle *sql.DB, srcEng, tgtEng, table string, requested []string) ([]string, error) {
	if len(requested) > 0 {
		out := make([]string, 0, len(requested))
		seen := make(map[string]bool, len(requested))
		for _, k := range requested {
			tk := strings.TrimSpace(k)
			if tk == "" {
				continue
			}
			if _, err := quoteIdent(srcEng, tk); err != nil {
				return nil, err
			}
			if _, err := quoteIdent(tgtEng, tk); err != nil {
				return nil, err
			}
			lk := strings.ToLower(tk)
			if !seen[lk] {
				seen[lk] = true
				out = append(out, tk)
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	for _, side := range []struct {
		h   *sql.DB
		eng string
	}{{srcHandle, srcEng}, {tgtHandle, tgtEng}} {
		if cols, err := describeTableWithHandle(ctx, side.h, side.eng, table); err == nil {
			var pks []string
			for _, c := range cols {
				if c.PrimaryKey {
					pks = append(pks, c.Name)
				}
			}
			if len(pks) > 0 {
				return pks, nil
			}
		}
	}
	return nil, fmt.Errorf("could not auto-detect primary key for table %q; specify keyColumns explicitly", table)
}

func unionDiffColumns(srcCols, tgtCols []string) []string {
	seen := make(map[string]bool, len(srcCols)+len(tgtCols))
	out := make([]string, 0, len(srcCols)+len(tgtCols))
	for _, c := range srcCols {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	var extras []string
	for _, c := range tgtCols {
		if !seen[c] {
			seen[c] = true
			extras = append(extras, c)
		}
	}
	sort.Strings(extras)
	return append(out, extras...)
}

func buildWherePK(engine string, keyCols []string, keyMap map[string]any) (string, bool) {
	parts := make([]string, 0, len(keyCols))
	for _, k := range keyCols {
		qk, err := quoteIdent(engine, k)
		if err != nil {
			return "", false
		}
		val := keyMap[k]
		if val == nil {
			parts = append(parts, qk+" IS NULL")
		} else {
			parts = append(parts, qk+" = "+formatSQLLiteral(engine, val))
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " AND "), true
}

// BuildDataSyncSQL generates SQL statements that bring target in line with source
// (INSERT added, UPDATE changed, DELETE removed). Returns nil if any identifier is unsafe.
func BuildDataSyncSQL(engine, table string, keyCols, cols []string, added, removed []map[string]any, changed []DataDiffRowChange) []string {
	eng := strings.ToLower(strings.TrimSpace(engine))
	if eng == "" {
		return nil
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return nil
	}
	qCols := make([]string, 0, len(cols))
	for _, c := range cols {
		qc, cerr := quoteIdent(eng, strings.TrimSpace(c))
		if cerr != nil {
			return nil
		}
		qCols = append(qCols, qc)
	}
	trimmedKeys := make([]string, 0, len(keyCols))
	for _, k := range keyCols {
		tk := strings.TrimSpace(k)
		if _, kerr := quoteIdent(eng, tk); kerr != nil {
			return nil
		}
		trimmedKeys = append(trimmedKeys, tk)
	}

	stmts := make([]string, 0, len(added)+len(changed)+len(removed))
	if len(qCols) > 0 {
		colList := strings.Join(qCols, ", ")
		for _, row := range added {
			vals := make([]string, len(cols))
			for i, c := range cols {
				vals[i] = formatSQLLiteral(eng, row[strings.TrimSpace(c)])
			}
			stmts = append(stmts, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s);", qTbl, colList, strings.Join(vals, ", ")))
		}
	}
	for _, ch := range changed {
		if len(ch.ChangedCols) == 0 || len(trimmedKeys) == 0 {
			continue
		}
		where, ok := buildWherePK(eng, trimmedKeys, ch.Key)
		if !ok {
			return nil
		}
		sets := make([]string, 0, len(ch.ChangedCols))
		for _, col := range ch.ChangedCols {
			tc := strings.TrimSpace(col)
			qc, cerr := quoteIdent(eng, tc)
			if cerr != nil {
				return nil
			}
			sets = append(sets, fmt.Sprintf("%s = %s", qc, formatSQLLiteral(eng, ch.After[tc])))
		}
		stmts = append(stmts, fmt.Sprintf("UPDATE %s SET %s WHERE %s;", qTbl, strings.Join(sets, ", "), where))
	}
	if len(trimmedKeys) > 0 {
		for _, row := range removed {
			where, ok := buildWherePK(eng, trimmedKeys, row)
			if !ok {
				return nil
			}
			stmts = append(stmts, fmt.Sprintf("DELETE FROM %s WHERE %s;", qTbl, where))
		}
	}
	return stmts
}

// DiffTableData compares rows between source and target tables by primary key (or explicit keyColumns).
func (m *Manager) DiffTableData(ctx context.Context, srcConn store.DBConnection, srcPw string, tgtConn store.DBConnection, tgtPw string, opts DataDiffOptions) (DataDiffResult, error) {
	table := strings.TrimSpace(opts.Table)
	if table == "" {
		return DataDiffResult{}, fmt.Errorf("table name is required for data diff")
	}
	srcConn = WithDatabase(srcConn, opts.SourceDatabase)
	tgtConn = WithDatabase(tgtConn, opts.TargetDatabase)
	srcEng := strings.ToLower(strings.TrimSpace(srcConn.Engine))
	tgtEng := strings.ToLower(strings.TrimSpace(tgtConn.Engine))

	if _, err := quoteTableIdent(srcEng, table); err != nil {
		return DataDiffResult{}, err
	}
	if _, err := quoteTableIdent(tgtEng, table); err != nil {
		return DataDiffResult{}, err
	}

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	srcHandle, releaseSrc, err := m.acquire(srcConn, srcPw)
	if err != nil {
		return DataDiffResult{}, scrubErrSecret(err, srcPw)
	}
	defer releaseSrc()

	tgtHandle, releaseTgt, err := m.acquire(tgtConn, tgtPw)
	if err != nil {
		return DataDiffResult{}, scrubErrSecret(err, tgtPw)
	}
	defer releaseTgt()

	keyCols, err := resolveDiffKeyColumns(ctx, srcHandle, tgtHandle, srcEng, tgtEng, table, opts.KeyColumns)
	if err != nil {
		return DataDiffResult{}, err
	}

	maxRows := normalizeDataDiffMaxRows(opts.MaxRows)
	srcCols, srcRows, srcTrunc, err := fetchRowsForDiff(ctx, srcHandle, srcEng, table, keyCols, maxRows)
	if err != nil {
		return DataDiffResult{}, scrubErrSecret(err, srcPw)
	}
	tgtCols, tgtRows, tgtTrunc, err := fetchRowsForDiff(ctx, tgtHandle, tgtEng, table, keyCols, maxRows)
	if err != nil {
		return DataDiffResult{}, scrubErrSecret(err, tgtPw)
	}

	cols := unionDiffColumns(srcCols, tgtCols)
	srcMap := make(map[string]map[string]any, len(srcRows))
	srcKeys := make([]string, 0, len(srcRows))
	for _, r := range srcRows {
		k, kerr := canonicalDiffKey(keyCols, r)
		if kerr != nil {
			return DataDiffResult{}, kerr
		}
		srcMap[k] = r
		srcKeys = append(srcKeys, k)
	}
	tgtMap := make(map[string]map[string]any, len(tgtRows))
	tgtKeys := make([]string, 0, len(tgtRows))
	for _, r := range tgtRows {
		k, kerr := canonicalDiffKey(keyCols, r)
		if kerr != nil {
			return DataDiffResult{}, kerr
		}
		tgtMap[k] = r
		tgtKeys = append(tgtKeys, k)
	}
	sort.Strings(srcKeys)
	sort.Strings(tgtKeys)

	res := DataDiffResult{
		Table:       table,
		KeyColumns:  keyCols,
		Columns:     cols,
		AddedRows:   make([]map[string]any, 0),
		RemovedRows: make([]map[string]any, 0),
		ChangedRows: make([]DataDiffRowChange, 0),
		Truncated:   srcTrunc || tgtTrunc,
	}

	for _, k := range srcKeys {
		sRow := srcMap[k]
		tRow, ok := tgtMap[k]
		if !ok {
			res.AddedRows = append(res.AddedRows, sRow)
			res.Summary.Added++
			continue
		}
		var changedCols []string
		for _, c := range cols {
			if !diffValuesEqual(tRow[c], sRow[c]) {
				changedCols = append(changedCols, c)
			}
		}
		if len(changedCols) == 0 {
			res.Summary.Unchanged++
			continue
		}
		sort.Strings(changedCols)
		keyMap := make(map[string]any, len(keyCols))
		for _, kc := range keyCols {
			keyMap[kc] = sRow[kc]
		}
		res.ChangedRows = append(res.ChangedRows, DataDiffRowChange{
			Key:         keyMap,
			Before:      tRow,
			After:       sRow,
			ChangedCols: changedCols,
		})
		res.Summary.Changed++
	}
	for _, k := range tgtKeys {
		if _, ok := srcMap[k]; !ok {
			res.RemovedRows = append(res.RemovedRows, tgtMap[k])
			res.Summary.Removed++
		}
	}

	res.SyncSQL = BuildDataSyncSQL(tgtEng, table, keyCols, cols, res.AddedRows, res.RemovedRows, res.ChangedRows)
	return res, nil
}

// ApplyDataSync executes sync SQL statements against tgtConn inside a single transaction.
// Refuses read-only connections and rolls back on any statement error.
func (m *Manager) ApplyDataSync(ctx context.Context, tgtConn store.DBConnection, tgtPw, database string, statements []string) error {
	if tgtConn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", tgtConn.Label)
	}
	if len(statements) == 0 {
		return fmt.Errorf("no sync SQL statements provided")
	}
	cleaned := make([]string, len(statements))
	for i, s := range statements {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return fmt.Errorf("sync SQL statement %d is empty", i+1)
		}
		cleaned[i] = trimmed
	}

	tgtConn = WithDatabase(tgtConn, database)
	handle, release, err := m.acquire(tgtConn, tgtPw)
	if err != nil {
		return scrubErrSecret(err, tgtPw)
	}
	defer release()

	ctx, cancel := ensureDBCtx(ctx, 30*time.Second)
	defer cancel()

	tx, err := handle.BeginTx(ctx, nil)
	if err != nil {
		return scrubErrSecret(err, tgtPw)
	}
	for i, stmt := range cleaned {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("sync statement %d failed: %w", i+1, scrubErrSecret(err, tgtPw))
		}
	}
	return scrubErrSecret(tx.Commit(), tgtPw)
}
