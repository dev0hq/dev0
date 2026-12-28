package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultStreamPreviewRows = 200
	maxStreamPreviewRows     = 1000
	defaultStreamSyncCap     = 5000
	maxStreamSyncCap         = 20000
)

// DataDiffStreamOptions configures a streaming cursor/hash row diff beyond the legacy 5,000-row cap.
type DataDiffStreamOptions struct {
	SourceDatabase    string   `json:"sourceDatabase,omitempty"`
	TargetDatabase    string   `json:"targetDatabase,omitempty"`
	Table             string   `json:"table"`
	KeyColumns        []string `json:"keyColumns,omitempty"`
	Where             string   `json:"where,omitempty"`
	MaxRows           int      `json:"maxRows,omitempty"` // 0 = stream all rows (no 5,000 cap)
	MaxPreviewRows    int      `json:"maxPreviewRows,omitempty"`
	MaxSyncStatements int      `json:"maxSyncStatements,omitempty"`
	Bidirectional     bool     `json:"bidirectional,omitempty"`
}

// DataDiffStreamResult holds exact streaming counts, rolling SHA-256 dataset hashes,
// bounded preview slices, and optional bidirectional sync SQL statements.
type DataDiffStreamResult struct {
	Table           string              `json:"table"`
	KeyColumns      []string            `json:"keyColumns"`
	Columns         []string            `json:"columns"`
	Where           string              `json:"where,omitempty"`
	AddedRows       []map[string]any    `json:"addedRows"`
	RemovedRows     []map[string]any    `json:"removedRows"`
	ChangedRows     []DataDiffRowChange `json:"changedRows"`
	Summary         DataDiffSummary     `json:"summary"`
	TotalSourceRows int64               `json:"totalSourceRows"`
	TotalTargetRows int64               `json:"totalTargetRows"`
	SourceHash      string              `json:"sourceHash"`
	TargetHash      string              `json:"targetHash"`
	SyncSQL         []string            `json:"syncSql"`
	ReverseSyncSQL  []string            `json:"reverseSyncSql,omitempty"`
	PreviewCapped   bool                `json:"previewCapped,omitempty"`
	SyncTruncated   bool                `json:"syncTruncated,omitempty"`
	Truncated       bool                `json:"truncated,omitempty"`
	DurationMs      int64               `json:"durationMs"`
}

func normalizeStreamPreviewLimit(n int) int {
	if n <= 0 {
		return defaultStreamPreviewRows
	}
	if n > maxStreamPreviewRows {
		return maxStreamPreviewRows
	}
	return n
}

func normalizeStreamSyncCap(n int) int {
	if n <= 0 {
		return defaultStreamSyncCap
	}
	if n > maxStreamSyncCap {
		return maxStreamSyncCap
	}
	return n
}

func checkBalancedWhereParens(s string, mode sqlScanMode) error {
	return checkBalancedParensWithLexer(s, mode)
}

func validateDataDiffWhere(where string) (string, error) {
	trimmed := strings.TrimSpace(where)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "\x00\r\n#") ||
		strings.Contains(trimmed, ";") ||
		strings.Contains(trimmed, "--") ||
		strings.Contains(trimmed, "/*") ||
		strings.Contains(trimmed, "*/") {
		return "", fmt.Errorf("blocked: WHERE filter contains forbidden token")
	}
	upper := strings.ToUpper(trimmed)
	for _, kw := range []string{"INTO OUTFILE", "INTO DUMPFILE", "LOAD_FILE"} {
		if strings.Contains(upper, kw) {
			return "", fmt.Errorf("blocked: WHERE filter contains forbidden keyword %s", kw)
		}
	}
	modes := []sqlScanMode{
		{backslashEscape: false, hashComment: false, bracketIdent: false},
		{backslashEscape: true, hashComment: false, bracketIdent: false},
		{backslashEscape: false, hashComment: false, bracketIdent: true},
	}
	for _, mode := range modes {
		if err := checkBalancedWhereParens(trimmed, mode); err != nil {
			return "", err
		}
		stmts, unclosed, _ := scanAndSplitSQLWithMode(trimmed, mode)
		if unclosed {
			return "", fmt.Errorf("blocked: WHERE filter contains unterminated string literal or comment")
		}
		for _, st := range stmts {
			for _, tok := range st.tokens {
				if tok.upper == "UNION" || tok.upper == "SELECT" {
					return "", fmt.Errorf("blocked: WHERE filter contains forbidden keyword %s", tok.upper)
				}
			}
		}
	}
	if err := ValidateQuery("SELECT 1 FROM dev0_diff_t WHERE "+trimmed, true, true); err != nil {
		return "", fmt.Errorf("blocked: invalid WHERE filter: %w", err)
	}
	return trimmed, nil
}

type diffCursor struct {
	rows     *sql.Rows
	cols     []string
	raw      []any
	ptrs     []any
	current  map[string]any
	buffered []map[string]any
	bufIdx   int
	done     bool
	count    int64
	maxRows  int
	trunc    bool
	hasher   hash.Hash
}

func isTextKeyType(typ string) bool {
	t := strings.ToLower(strings.TrimSpace(typ))
	for _, needle := range []string{"char", "text", "clob", "varchar", "nvarchar", "nchar", "citext", "uuid", "guid"} {
		if strings.Contains(t, needle) {
			return true
		}
	}
	return false
}

func resolveKeyTextMap(ctx context.Context, handle *sql.DB, engine, table string, keyCols []string) map[string]bool {
	out := make(map[string]bool, len(keyCols))
	cols, err := describeTableWithHandle(ctx, handle, engine, table)
	if err != nil {
		return out
	}
	for _, c := range cols {
		if isTextKeyType(c.Type) {
			out[strings.ToLower(c.Name)] = true
		}
	}
	return out
}

func formatDiffOrderExpr(engine, quotedCol string, isText bool) string {
	if !isText {
		return quotedCol
	}
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "sqlite":
		return quotedCol + " COLLATE BINARY"
	case "mysql", "mariadb":
		return "BINARY " + quotedCol
	case "postgres":
		return quotedCol + ` COLLATE "C"`
	case "mssql":
		return quotedCol + " COLLATE Latin1_General_BIN2"
	default:
		return quotedCol
	}
}

func openDiffCursor(ctx context.Context, handle *sql.DB, engine, table string, keyCols []string, textKeys map[string]bool, where string, maxRows int) (*diffCursor, error) {
	qTbl, err := quoteTableIdent(engine, table)
	if err != nil {
		return nil, err
	}
	orderCols := make([]string, 0, len(keyCols))
	for _, k := range keyCols {
		qk, qerr := quoteIdent(engine, k)
		if qerr != nil {
			return nil, qerr
		}
		orderCols = append(orderCols, formatDiffOrderExpr(engine, qk, textKeys[strings.ToLower(k)]))
	}
	var qb strings.Builder
	qb.WriteString("SELECT * FROM ")
	qb.WriteString(qTbl)
	if where != "" {
		qb.WriteString(" WHERE (")
		qb.WriteString(where)
		qb.WriteString(")")
	}
	qb.WriteString(" ORDER BY ")
	qb.WriteString(strings.Join(orderCols, ", "))

	rows, err := handle.QueryContext(ctx, qb.String())
	if err != nil {
		return nil, err
	}
	cols, err := rows.Columns()
	if err != nil {
		_ = rows.Close() //nolint:sqlclosecheck // ownership transfers to returned diffCursor.Close() on success
		return nil, err
	}
	if rerr := rows.Err(); rerr != nil {
		_ = rows.Close()
		return nil, rerr
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	return &diffCursor{
		rows:    rows,
		cols:    cols,
		raw:     raw,
		ptrs:    ptrs,
		maxRows: maxRows,
		hasher:  sha256.New(),
	}, nil
}

func (c *diffCursor) Close() {
	if c != nil && c.rows != nil {
		_ = c.rows.Close()
	}
}

func (c *diffCursor) bufferAndClose(ctx context.Context) error {
	if c == nil || c.rows == nil {
		return nil
	}
	defer func() {
		_ = c.rows.Close()
		c.rows = nil
	}()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !c.rows.Next() {
			if err := c.rows.Err(); err != nil {
				return err
			}
			break
		}
		if c.maxRows > 0 && len(c.buffered) >= c.maxRows {
			c.trunc = true
			break
		}
		for i := range c.raw {
			c.raw[i] = nil
		}
		if err := c.rows.Scan(c.ptrs...); err != nil {
			return err
		}
		rec := make(map[string]any, len(c.cols))
		for i, col := range c.cols {
			rec[col] = normalizeDiffCell(c.raw[i])
		}
		c.buffered = append(c.buffered, rec)
	}
	return nil
}

func (c *diffCursor) Next(ctx context.Context, colsUnion []string) error {
	if c.done {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var rec map[string]any
	if c.rows == nil {
		if c.bufIdx >= len(c.buffered) {
			c.current = nil
			c.done = true
			return nil
		}
		rec = c.buffered[c.bufIdx]
		c.bufIdx++
	} else {
		if !c.rows.Next() {
			if err := c.rows.Err(); err != nil {
				return err
			}
			c.current = nil
			c.done = true
			return nil
		}
		if c.maxRows > 0 && c.count >= int64(c.maxRows) {
			c.trunc = true
			c.current = nil
			c.done = true
			return nil
		}
		for i := range c.raw {
			c.raw[i] = nil
		}
		if err := c.rows.Scan(c.ptrs...); err != nil {
			return err
		}
		rec = make(map[string]any, len(c.cols))
		for i, col := range c.cols {
			rec[col] = normalizeDiffCell(c.raw[i])
		}
	}
	// Hash canonical row values across the union column order for cross-side equality fingerprint.
	vals := make([]any, len(colsUnion))
	for i, col := range colsUnion {
		vals[i] = canonicalDiffValue(rec[col])
	}
	if b, err := json.Marshal(vals); err == nil {
		_, _ = c.hasher.Write(b)
		_, _ = c.hasher.Write([]byte{'\n'})
	}
	c.current = rec
	c.count++
	return nil
}

func (c *diffCursor) SumHex() string {
	return hex.EncodeToString(c.hasher.Sum(nil))
}

func toInt64Exact(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint:
		return int64(n), true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n <= 1<<63-1 {
			return int64(n), true
		}
	}
	return 0, false
}

func toFloat64Val(v any) (float64, bool) {
	switch n := v.(type) {
	case float32:
		return float64(n), true
	case float64:
		return n, true
	default:
		if i, ok := toInt64Exact(v); ok {
			return float64(i), true
		}
		return 0, false
	}
}

func compareDiffCell(a, b any) int {
	na := normalizeDiffCell(a)
	nb := normalizeDiffCell(b)
	if na == nil && nb == nil {
		return 0
	}
	if na == nil {
		return -1
	}
	if nb == nil {
		return 1
	}
	if ia, okA := toInt64Exact(na); okA {
		if ib, okB := toInt64Exact(nb); okB {
			if ia < ib {
				return -1
			}
			if ia > ib {
				return 1
			}
			return 0
		}
	}
	if fa, okA := toFloat64Val(na); okA {
		if fb, okB := toFloat64Val(nb); okB {
			if fa < fb {
				return -1
			}
			if fa > fb {
				return 1
			}
			return 0
		}
	}
	if ba, okA := na.(bool); okA {
		if bb, okB := nb.(bool); okB {
			if ba == bb {
				return 0
			}
			if !ba {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(fmt.Sprint(na), fmt.Sprint(nb))
}

func compareDiffKeys(keyCols []string, a, b map[string]any) int {
	for _, k := range keyCols {
		if cmp := compareDiffCell(a[k], b[k]); cmp != 0 {
			return cmp
		}
	}
	return 0
}

func extractKeyMap(keyCols []string, row map[string]any) map[string]any {
	km := make(map[string]any, len(keyCols))
	for _, k := range keyCols {
		km[k] = row[k]
	}
	return km
}

// DiffTableDataStream streams ordered rows from source and target tables in constant memory
// (lifting the legacy 5,000-row cap), computes rolling SHA-256 dataset hashes, supports an
// optional validated WHERE filter, and generates forward & optional reverse sync SQL.
func (m *Manager) DiffTableDataStream(
	ctx context.Context,
	srcConn store.DBConnection,
	srcPw string,
	tgtConn store.DBConnection,
	tgtPw string,
	opts DataDiffStreamOptions,
) (DataDiffStreamResult, error) {
	started := time.Now()
	table := strings.TrimSpace(opts.Table)
	if table == "" {
		return DataDiffStreamResult{}, fmt.Errorf("table name is required for streaming data diff")
	}
	cleanWhere, err := validateDataDiffWhere(opts.Where)
	if err != nil {
		return DataDiffStreamResult{}, err
	}
	srcConn = WithDatabase(srcConn, opts.SourceDatabase)
	tgtConn = WithDatabase(tgtConn, opts.TargetDatabase)
	srcEng := strings.ToLower(strings.TrimSpace(srcConn.Engine))
	tgtEng := strings.ToLower(strings.TrimSpace(tgtConn.Engine))

	if _, err := quoteTableIdent(srcEng, table); err != nil {
		return DataDiffStreamResult{}, err
	}
	if _, err := quoteTableIdent(tgtEng, table); err != nil {
		return DataDiffStreamResult{}, err
	}

	ctx, cancel := ensureDBCtx(ctx, 2*time.Minute)
	defer cancel()

	srcHandle, releaseSrc, err := m.acquire(srcConn, srcPw)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	defer releaseSrc()

	tgtHandle, releaseTgt, err := m.acquire(tgtConn, tgtPw)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}
	defer releaseTgt()

	keyCols, err := resolveDiffKeyColumns(ctx, srcHandle, tgtHandle, srcEng, tgtEng, table, opts.KeyColumns)
	if err != nil {
		return DataDiffStreamResult{}, err
	}

	maxRows := opts.MaxRows
	if maxRows < 0 {
		maxRows = 0
	}
	srcTextKeys := resolveKeyTextMap(ctx, srcHandle, srcEng, table, keyCols)
	tgtTextKeys := resolveKeyTextMap(ctx, tgtHandle, tgtEng, table, keyCols)
	srcCur, err := openDiffCursor(ctx, srcHandle, srcEng, table, keyCols, srcTextKeys, cleanWhere, maxRows)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	defer srcCur.Close()

	// Avoid dual open cursors on single-connection SQLite pools during self-diff.
	if srcHandle == tgtHandle {
		if err := srcCur.bufferAndClose(ctx); err != nil {
			return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
		}
	}

	tgtCur, err := openDiffCursor(ctx, tgtHandle, tgtEng, table, keyCols, tgtTextKeys, cleanWhere, maxRows)
	if err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}
	defer tgtCur.Close()

	cols := unionDiffColumns(srcCur.cols, tgtCur.cols)
	previewCap := normalizeStreamPreviewLimit(opts.MaxPreviewRows)
	syncCap := normalizeStreamSyncCap(opts.MaxSyncStatements)

	res := DataDiffStreamResult{
		Table:       table,
		KeyColumns:  keyCols,
		Columns:     cols,
		Where:       cleanWhere,
		AddedRows:   make([]map[string]any, 0),
		RemovedRows: make([]map[string]any, 0),
		ChangedRows: make([]DataDiffRowChange, 0),
		SyncSQL:     make([]string, 0),
	}
	if opts.Bidirectional {
		res.ReverseSyncSQL = make([]string, 0)
	}

	appendSync := func(fwdStmt, revStmt string) {
		if fwdStmt != "" {
			if len(res.SyncSQL) < syncCap {
				res.SyncSQL = append(res.SyncSQL, fwdStmt)
			} else {
				res.SyncTruncated = true
			}
		}
		if opts.Bidirectional && revStmt != "" {
			if len(res.ReverseSyncSQL) < syncCap {
				res.ReverseSyncSQL = append(res.ReverseSyncSQL, revStmt)
			} else {
				res.SyncTruncated = true
			}
		}
	}

	if err := srcCur.Next(ctx, cols); err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, srcPw)
	}
	if err := tgtCur.Next(ctx, cols); err != nil {
		return DataDiffStreamResult{}, scrubErrSecret(err, tgtPw)
	}

	var prevSrc, prevTgt map[string]any
	advanceSrc := func() error {
		prevSrc = srcCur.current
		if err := srcCur.Next(ctx, cols); err != nil {
			return scrubErrSecret(err, srcPw)
		}
		if srcCur.current != nil && prevSrc != nil && compareDiffKeys(keyCols, prevSrc, srcCur.current) > 0 {
			return fmt.Errorf("source table %q key ordering mismatch (check collation across engines)", table)
		}
		return nil
	}
	advanceTgt := func() error {
		prevTgt = tgtCur.current
		if err := tgtCur.Next(ctx, cols); err != nil {
			return scrubErrSecret(err, tgtPw)
		}
		if tgtCur.current != nil && prevTgt != nil && compareDiffKeys(keyCols, prevTgt, tgtCur.current) > 0 {
			return fmt.Errorf("target table %q key ordering mismatch (check collation across engines)", table)
		}
		return nil
	}

	for !srcCur.done || !tgtCur.done {
		var cmp int
		switch {
		case tgtCur.done:
			cmp = -1
		case srcCur.done:
			cmp = 1
		default:
			cmp = compareDiffKeys(keyCols, srcCur.current, tgtCur.current)
		}

		switch {
		case cmp < 0:
			// Added in source (missing in target).
			row := srcCur.current
			res.Summary.Added++
			if len(res.AddedRows) < previewCap {
				res.AddedRows = append(res.AddedRows, row)
			} else {
				res.PreviewCapped = true
			}
			if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
				fwd := ""
				if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, []map[string]any{row}, nil, nil); len(s) > 0 {
					fwd = s[0]
				}
				rev := ""
				if opts.Bidirectional {
					if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, nil, []map[string]any{row}, nil); len(s) > 0 {
						rev = s[0]
					}
				}
				appendSync(fwd, rev)
			} else {
				res.SyncTruncated = true
			}
			if err := advanceSrc(); err != nil {
				return DataDiffStreamResult{}, err
			}

		case cmp > 0:
			// Removed from source (exists only in target).
			row := tgtCur.current
			res.Summary.Removed++
			if len(res.RemovedRows) < previewCap {
				res.RemovedRows = append(res.RemovedRows, row)
			} else {
				res.PreviewCapped = true
			}
			if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
				fwd := ""
				if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, nil, []map[string]any{row}, nil); len(s) > 0 {
					fwd = s[0]
				}
				rev := ""
				if opts.Bidirectional {
					if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, []map[string]any{row}, nil, nil); len(s) > 0 {
						rev = s[0]
					}
				}
				appendSync(fwd, rev)
			} else {
				res.SyncTruncated = true
			}
			if err := advanceTgt(); err != nil {
				return DataDiffStreamResult{}, err
			}

		default:
			sRow := srcCur.current
			tRow := tgtCur.current
			var changedCols []string
			for _, c := range cols {
				if !diffValuesEqual(tRow[c], sRow[c]) {
					changedCols = append(changedCols, c)
				}
			}
			if len(changedCols) == 0 {
				res.Summary.Unchanged++
			} else {
				sort.Strings(changedCols)
				km := extractKeyMap(keyCols, sRow)
				change := DataDiffRowChange{
					Key:         km,
					Before:      tRow,
					After:       sRow,
					ChangedCols: changedCols,
				}
				res.Summary.Changed++
				if len(res.ChangedRows) < previewCap {
					res.ChangedRows = append(res.ChangedRows, change)
				} else {
					res.PreviewCapped = true
				}
				if len(res.SyncSQL) < syncCap || (opts.Bidirectional && len(res.ReverseSyncSQL) < syncCap) {
					fwd := ""
					if s := BuildDataSyncSQL(tgtEng, table, keyCols, cols, nil, nil, []DataDiffRowChange{change}); len(s) > 0 {
						fwd = s[0]
					}
					rev := ""
					if opts.Bidirectional {
						revChange := DataDiffRowChange{Key: km, Before: sRow, After: tRow, ChangedCols: changedCols}
						if s := BuildDataSyncSQL(srcEng, table, keyCols, cols, nil, nil, []DataDiffRowChange{revChange}); len(s) > 0 {
							rev = s[0]
						}
					}
					appendSync(fwd, rev)
				} else {
					res.SyncTruncated = true
				}
			}
			if err := advanceSrc(); err != nil {
				return DataDiffStreamResult{}, err
			}
			if err := advanceTgt(); err != nil {
				return DataDiffStreamResult{}, err
			}
		}
	}

	res.TotalSourceRows = srcCur.count
	res.TotalTargetRows = tgtCur.count
	res.SourceHash = srcCur.SumHex()
	res.TargetHash = tgtCur.SumHex()
	res.Truncated = srcCur.trunc || tgtCur.trunc
	res.DurationMs = time.Since(started).Milliseconds()
	return res, nil
}
