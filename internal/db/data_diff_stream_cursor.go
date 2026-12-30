package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"strings"
)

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

// bufferAndClose drains up to limit rows into memory and closes the underlying SQL cursor
// so single-connection pools (e.g. SQLite self-diffs) never deadlock on dual open cursors.
func (c *diffCursor) bufferAndClose(ctx context.Context, limit int) error {
	if c == nil || c.rows == nil {
		return nil
	}
	defer func() {
		_ = c.rows.Close()
		c.rows = nil
	}()
	effective := limit
	if c.maxRows > 0 && (effective <= 0 || c.maxRows < effective) {
		effective = c.maxRows
	}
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
		if effective > 0 && len(c.buffered) >= effective {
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
		if uint64(n) <= 1<<63-1 {
			return int64(n), true
		}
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
