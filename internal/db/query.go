package db

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

var plainNegNumRe = regexp.MustCompile(`^-\d+(\.\d+)?$`)

// CancelQuery aborts a running query for queryID if still active.
func (m *Manager) CancelQuery(queryID string) {
	m.mu.Lock()
	entry, ok := m.cancels[queryID]
	delete(m.cancels, queryID)
	m.mu.Unlock()
	if ok && entry.cancel != nil {
		entry.cancel()
	}
}

const (
	defaultQueryTimeoutSec = 30
	minQueryTimeoutSec     = 1
	maxQueryTimeoutSec     = 300
)

// NormalizeQueryTimeout clamps a requested timeout in seconds to [1s, 300s], defaulting to 30s when <= 0.
func NormalizeQueryTimeout(timeoutSec int) time.Duration {
	if timeoutSec <= 0 {
		return defaultQueryTimeoutSec * time.Second
	}
	if timeoutSec < minQueryTimeoutSec {
		return minQueryTimeoutSec * time.Second
	}
	if timeoutSec > maxQueryTimeoutSec {
		return maxQueryTimeoutSec * time.Second
	}
	return time.Duration(timeoutSec) * time.Second
}

// returnsResultRows reports whether sqlText should be executed via QueryContext (returning row sets)
// rather than ExecContext. It handles SELECT/WITH/SHOW/PRAGMA/EXPLAIN/VALUES/TABLE/DESCRIBE/DESC
// and any statement containing a top-level RETURNING clause (ignoring comments and string literals).
func returnsResultRows(sqlText string) bool {
	stmts, _ := scanAndSplitSQL(sqlText)
	if len(stmts) == 0 || len(stmts[0].tokens) == 0 {
		return false
	}
	switch stmts[0].tokens[0].upper {
	case "SELECT", "WITH", "SHOW", "PRAGMA", "EXPLAIN", "VALUES", "TABLE", "DESCRIBE", "DESC":
		return true
	}
	for _, stmt := range stmts {
		for _, tok := range stmt.tokens {
			if tok.depth == 0 && tok.upper == "RETURNING" {
				return true
			}
		}
	}
	return false
}

// RunQuery validates safe-mode rules, applies pagination to SELECTs, and executes with cancellation support.
func (m *Manager) RunQuery(queryID string, conn store.DBConnection, password, sqlText string, safeMode bool, limit, offset int) (QueryResult, error) {
	return m.RunQueryWithTimeout(queryID, conn, password, sqlText, safeMode, limit, offset, defaultQueryTimeoutSec)
}

// RunQueryWithTimeout validates safe-mode rules, applies pagination to SELECTs, and executes with a configurable timeout (1s-300s, default 30s).
func (m *Manager) RunQueryWithTimeout(queryID string, conn store.DBConnection, password, sqlText string, safeMode bool, limit, offset, timeoutSec int) (QueryResult, error) {
	if err := ValidateQuery(sqlText, conn.ReadOnly, safeMode); err != nil {
		return QueryResult{}, err
	}
	execSQL := InjectPaginationForEngine(conn.Engine, sqlText, limit, offset)
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return QueryResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), NormalizeQueryTimeout(timeoutSec))
	if queryID != "" {
		m.mu.Lock()
		prev, hadPrev := m.cancels[queryID]
		m.nextCancelID++
		tokenID := m.nextCancelID
		m.cancels[queryID] = cancelEntry{id: tokenID, cancel: cancel}
		m.mu.Unlock()
		if hadPrev && prev.cancel != nil {
			prev.cancel()
		}
		defer func() {
			m.mu.Lock()
			if cur, exists := m.cancels[queryID]; exists && cur.id == tokenID {
				delete(m.cancels, queryID)
			}
			m.mu.Unlock()
			cancel()
		}()
	} else {
		defer cancel()
	}

	start := time.Now()
	pinned, hasTx := m.activeTx(conn.ID, conn.DatabaseName)
	if returnsResultRows(execSQL) {
		var (
			res QueryResult
			err error
		)
		if hasTx {
			res, err = queryAllResultSetsWithArgs(ctx, pinned, execSQL)
		} else {
			res, err = queryAllResultSets(ctx, handle, execSQL)
		}
		if err != nil {
			return QueryResult{}, err
		}
		res.DurationMs = time.Since(start).Milliseconds()
		res.ExecutedSQL = execSQL
		return res, nil
	}

	var res sql.Result
	if hasTx {
		res, err = pinned.ExecContext(ctx, execSQL)
	} else {
		res, err = handle.ExecContext(ctx, execSQL)
	}
	if err != nil {
		return QueryResult{}, err
	}
	affected, _ := res.RowsAffected()
	return QueryResult{
		Columns:      []string{"affected_rows"},
		Rows:         [][]any{{affected}},
		RowCount:     1,
		AffectedRows: affected,
		DurationMs:   time.Since(start).Milliseconds(),
		ExecutedSQL:  execSQL,
	}, nil
}

func scanResultSet(rows *sql.Rows, cols []string, byteBudget int) (QueryResultSet, int, error) {
	data := make([][]any, 0, 64)
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	totalBytes := 0
	truncated := false
	warning := ""
	if byteBudget <= 0 {
		return QueryResultSet{
			Columns:   cols,
			Rows:      data,
			RowCount:  0,
			Truncated: true,
			Warning:   fmt.Sprintf("result truncated at %d MiB", maxQueryBytes>>20),
		}, 0, nil
	}
	for rows.Next() {
		if len(data) >= maxQueryRows {
			truncated = true
			warning = fmt.Sprintf("result truncated at %d rows", maxQueryRows)
			break
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return QueryResultSet{}, totalBytes, err
		}
		norm := make([]any, len(cols))
		for i, v := range raw {
			switch val := v.(type) {
			case []byte:
				if len(val) > maxCellBytes {
					s := string(val[:maxCellBytes]) + "... [truncated]"
					norm[i] = s
					totalBytes += len(s)
				} else {
					s := string(val)
					norm[i] = s
					totalBytes += len(s)
				}
			case string:
				if len(val) > maxCellBytes {
					s := val[:maxCellBytes] + "... [truncated]"
					norm[i] = s
					totalBytes += len(s)
				} else {
					norm[i] = val
					totalBytes += len(val)
				}
			default:
				norm[i] = val
				totalBytes += 16
			}
		}
		data = append(data, norm)
		if totalBytes >= byteBudget {
			truncated = true
			warning = fmt.Sprintf("result truncated at %d MiB", maxQueryBytes>>20)
			break
		}
	}
	return QueryResultSet{
		Columns:   cols,
		Rows:      data,
		RowCount:  len(data),
		Truncated: truncated,
		Warning:   warning,
	}, totalBytes, nil
}

func queryAllResultSets(ctx context.Context, handle *sql.DB, execSQL string) (QueryResult, error) {
	return queryAllResultSetsWithArgs(ctx, handle, execSQL)
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func queryAllResultSetsWithArgs(ctx context.Context, handle sqlQueryer, execSQL string, args ...any) (QueryResult, error) {
	rows, err := handle.QueryContext(ctx, execSQL, args...)
	if err != nil {
		return QueryResult{}, err
	}
	defer func() { _ = rows.Close() }()

	sets := make([]QueryResultSet, 0, 1)
	totalBytes := 0
	var extraWarning string

	for {
		if len(sets) >= maxResultSets {
			extraWarning = fmt.Sprintf("result sets truncated at %d", maxResultSets)
			break
		}
		cols, err := rows.Columns()
		if err != nil {
			return QueryResult{}, err
		}
		if len(cols) > 0 || len(sets) == 0 {
			rs, usedBytes, err := scanResultSet(rows, cols, maxQueryBytes-totalBytes)
			if err != nil {
				return QueryResult{}, err
			}
			totalBytes += usedBytes
			sets = append(sets, rs)
			if totalBytes >= maxQueryBytes {
				break
			}
		}
		if !rows.NextResultSet() {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return QueryResult{}, err
	}

	out := QueryResult{ResultSets: sets}
	if len(sets) > 0 {
		first := sets[0]
		out.Columns = first.Columns
		out.Rows = first.Rows
		out.RowCount = first.RowCount
		out.Truncated = first.Truncated
		out.Warning = first.Warning
	}
	if extraWarning != "" {
		out.Truncated = true
		if out.Warning != "" {
			out.Warning += "; " + extraWarning
		} else {
			out.Warning = extraWarning
		}
	}
	return out, nil
}

// ExplainQuery executes a read-only EXPLAIN against handle and returns a normalized QueryPlan.
// It strictly blocks write statements, multi-statement SQL, and EXPLAIN ANALYZE/ANALYSE.
func ExplainQuery(ctx context.Context, handle *sql.DB, engine, sqlStr string) (QueryPlan, error) {
	trimmed := strings.TrimSpace(sqlStr)
	if trimmed == "" {
		return QueryPlan{}, fmt.Errorf("query is empty")
	}
	stmts, unclosed := scanAndSplitSQL(trimmed)
	if unclosed {
		return QueryPlan{}, fmt.Errorf("blocked: SQL contains unterminated string literal or comment")
	}
	if len(stmts) != 1 {
		return QueryPlan{}, fmt.Errorf("EXPLAIN supports a single SQL statement")
	}
	if err := ValidateQuery(trimmed, true, true); err != nil {
		return QueryPlan{}, err
	}

	eng := strings.ToLower(strings.TrimSpace(engine))
	stmt := strings.TrimRight(trimmed, "; \t\r\n")
	format := "text"
	if firstSQLVerb(stmt) != "EXPLAIN" {
		switch eng {
		case "sqlite":
			stmt = "EXPLAIN QUERY PLAN " + stmt
			format = "sqlite"
		case "postgres":
			stmt = "EXPLAIN (FORMAT JSON) " + stmt
			format = "json"
		case "mysql", "mariadb":
			stmt = "EXPLAIN FORMAT=JSON " + stmt
			format = "json"
		default:
			stmt = "EXPLAIN " + stmt
		}
	} else {
		switch eng {
		case "sqlite":
			format = "sqlite"
		case "postgres", "mysql", "mariadb":
			if strings.Contains(strings.ToUpper(stmt), "JSON") {
				format = "json"
			}
		}
	}

	start := time.Now()
	qr, err := queryAllResultSets(ctx, handle, stmt)
	if err != nil {
		return QueryPlan{}, err
	}
	plan := QueryPlan{
		Engine:     eng,
		Format:     format,
		Statement:  stmt,
		Columns:    qr.Columns,
		RawRows:    qr.Rows,
		Nodes:      make([]PlanNode, 0),
		DurationMs: time.Since(start).Milliseconds(),
	}

	switch {
	case eng == "sqlite" && isSQLiteQueryPlanCols(qr.Columns):
		plan.Format = "sqlite"
		plan.Nodes = parseSQLitePlanRows(qr.Rows)
	case eng == "postgres" && len(qr.Rows) > 0 && len(qr.Rows[0]) > 0:
		if raw, ok := extractJSONText(qr.Rows); ok {
			if nodes, err := parsePostgresPlanJSON(raw); err == nil {
				plan.Format = "json"
				plan.RawJSON = raw
				plan.Nodes = nodes
			}
		}
	case isMySQLFamily(eng) && len(qr.Rows) > 0 && len(qr.Rows[0]) > 0:
		if raw, ok := extractJSONText(qr.Rows); ok {
			if nodes, err := parseMySQLPlanJSON(raw); err == nil {
				plan.Format = "json"
				plan.RawJSON = raw
				plan.Nodes = nodes
			}
		}
	}
	if len(plan.Nodes) == 0 && len(qr.Rows) > 0 {
		plan.Nodes = parseFallbackPlanRows(qr.Columns, qr.Rows)
	}
	return plan, nil
}

// ExplainQuery acquires a pooled handle for conn and executes a safe read-only EXPLAIN.
func (m *Manager) ExplainQuery(ctx context.Context, conn store.DBConnection, password, sqlStr string) (QueryPlan, error) {
	if err := ValidateQuery(sqlStr, true, true); err != nil {
		return QueryPlan{}, err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return QueryPlan{}, err
	}
	defer release()
	return ExplainQuery(ctx, handle, conn.Engine, sqlStr)
}

// ExplainQueryAnalyze executes a rollback-wrapped EXPLAIN ANALYZE for a single read-only query.
// It always executes inside a rolled-back transaction so no mutations can ever commit.
func ExplainQueryAnalyze(ctx context.Context, handle *sql.DB, engine, sqlStr string) (QueryPlan, error) {
	trimmed := strings.TrimSpace(sqlStr)
	if trimmed == "" {
		return QueryPlan{}, fmt.Errorf("query is empty")
	}
	stmts, unclosed := scanAndSplitSQL(trimmed)
	if unclosed {
		return QueryPlan{}, fmt.Errorf("blocked: SQL contains unterminated string literal or comment")
	}
	if len(stmts) != 1 {
		return QueryPlan{}, fmt.Errorf("EXPLAIN ANALYZE supports a single SQL statement")
	}
	if err := ValidateQuery(trimmed, true, true); err != nil {
		return QueryPlan{}, err
	}
	if firstSQLVerb(trimmed) == "EXPLAIN" {
		return QueryPlan{}, fmt.Errorf("pass the underlying SELECT/WITH query without an EXPLAIN prefix")
	}

	eng := strings.ToLower(strings.TrimSpace(engine))
	stmt := strings.TrimRight(trimmed, "; \t\r\n")

	tx, err := handle.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		// Some SQLite/MySQL drivers may reject ReadOnly tx option; retry standard tx with guaranteed rollback.
		tx, err = handle.BeginTx(ctx, nil)
		if err != nil {
			return QueryPlan{}, fmt.Errorf("begin rollback transaction for EXPLAIN ANALYZE: %w", err)
		}
	}
	defer func() { _ = tx.Rollback() }()

	start := time.Now()
	switch eng {
	case "postgres":
		execStmt := "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) " + stmt
		qr, qerr := queryAllResultSetsWithArgs(ctx, tx, execStmt)
		if qerr != nil {
			return QueryPlan{}, qerr
		}
		plan := QueryPlan{
			Engine:     eng,
			Format:     "json",
			Statement:  execStmt,
			Columns:    qr.Columns,
			RawRows:    qr.Rows,
			Nodes:      make([]PlanNode, 0),
			DurationMs: time.Since(start).Milliseconds(),
			Analyzed:   true,
			RolledBack: true,
		}
		if raw, ok := extractJSONText(qr.Rows); ok {
			if nodes, perr := parsePostgresPlanJSON(raw); perr == nil {
				plan.RawJSON = raw
				plan.Nodes = nodes
			}
		}
		if len(plan.Nodes) == 0 && len(qr.Rows) > 0 {
			plan.Nodes = parseFallbackPlanRows(qr.Columns, qr.Rows)
		}
		return plan, nil

	case "mysql", "mariadb":
		execStmt := "EXPLAIN ANALYZE " + stmt
		qr, qerr := queryAllResultSetsWithArgs(ctx, tx, execStmt)
		if qerr != nil {
			return QueryPlan{}, qerr
		}
		return QueryPlan{
			Engine:     eng,
			Format:     "text",
			Statement:  execStmt,
			Columns:    qr.Columns,
			RawRows:    qr.Rows,
			Nodes:      parseFallbackPlanRows(qr.Columns, qr.Rows),
			DurationMs: time.Since(start).Milliseconds(),
			Analyzed:   true,
			RolledBack: true,
		}, nil

	case "sqlite":
		planStmt := "EXPLAIN QUERY PLAN " + stmt
		qr, qerr := queryAllResultSetsWithArgs(ctx, tx, planStmt)
		if qerr != nil {
			return QueryPlan{}, qerr
		}
		execStart := time.Now()
		actualRes, aerr := queryAllResultSetsWithArgs(ctx, tx, InjectPagination(stmt, maxQueryRows, 0))
		if aerr != nil {
			return QueryPlan{}, aerr
		}
		actualMs := float64(time.Since(execStart).Microseconds()) / 1000.0
		actualRows := int64(actualRes.RowCount)
		nodes := parseSQLitePlanRows(qr.Rows)
		if len(nodes) == 0 && len(qr.Rows) > 0 {
			nodes = parseFallbackPlanRows(qr.Columns, qr.Rows)
		}
		for i := range nodes {
			if i == 0 {
				r := actualRows
				ms := actualMs
				nodes[i].ActualRows = &r
				nodes[i].ActualTimeMs = &ms
			}
		}
		return QueryPlan{
			Engine:     eng,
			Format:     "sqlite",
			Statement:  planStmt,
			Columns:    qr.Columns,
			RawRows:    qr.Rows,
			Nodes:      nodes,
			DurationMs: time.Since(start).Milliseconds(),
			Analyzed:   true,
			RolledBack: true,
		}, nil

	default:
		return QueryPlan{}, fmt.Errorf("EXPLAIN ANALYZE is not supported for engine %q", engine)
	}
}

// ExplainQueryAnalyze acquires a pooled handle and runs rollback-wrapped EXPLAIN ANALYZE.
// Production connections are blocked unless confirmProd is true.
func (m *Manager) ExplainQueryAnalyze(ctx context.Context, conn store.DBConnection, password, sqlStr string, confirmProd bool) (QueryPlan, error) {
	if IsProdEnv(conn.Env) && !confirmProd {
		return QueryPlan{}, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", conn.Label)
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return QueryPlan{}, err
	}
	defer release()
	return ExplainQueryAnalyze(ctx, handle, conn.Engine, sqlStr)
}

func extractJSONText(rows [][]any) (string, bool) {
	var sb strings.Builder
	for i, r := range rows {
		if len(r) == 0 || r[0] == nil {
			continue
		}
		if i > 0 {
			sb.WriteByte('\n')
		}
		fmt.Fprint(&sb, r[0])
	}
	raw := strings.TrimSpace(sb.String())
	if raw == "" || (raw[0] != '{' && raw[0] != '[') {
		return "", false
	}
	return raw, true
}

func parseFallbackPlanRows(cols []string, rows [][]any) []PlanNode {
	nodes := make([]PlanNode, 0, len(rows))
	for i, r := range rows {
		parts := make([]string, 0, len(r))
		for j, cell := range r {
			if cell == nil {
				continue
			}
			if j < len(cols) && cols[j] != "" {
				parts = append(parts, fmt.Sprintf("%s=%v", cols[j], cell))
			} else {
				parts = append(parts, fmt.Sprint(cell))
			}
		}
		nodes = append(nodes, PlanNode{
			ID:     strconv.Itoa(i + 1),
			Op:     "STEP",
			Detail: strings.Join(parts, " · "),
		})
	}
	return nodes
}

func sanitizeCSVCell(cell string) string {
	if cell == "" {
		return ""
	}
	checkPrefix := func(s string) bool {
		if s == "" {
			return false
		}
		switch s[0] {
		case '=', '+', '@', '\t', '\r', '\n':
			return true
		case '-':
			return !plainNegNumRe.MatchString(strings.TrimSpace(s))
		default:
			return false
		}
	}
	trimmed := strings.TrimLeft(cell, " \v\f")
	if checkPrefix(cell) || checkPrefix(trimmed) {
		return "'" + cell
	}
	return cell
}

// ExportCSV serializes a QueryResult into RFC 4180 CSV text with spreadsheet formula neutralization.
func ExportCSV(res QueryResult) (string, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	hdr := make([]string, len(res.Columns))
	for i, c := range res.Columns {
		hdr[i] = sanitizeCSVCell(c)
	}
	if err := w.Write(hdr); err != nil {
		return "", err
	}
	approxBytes := buf.Len()
	for i, row := range res.Rows {
		rec := make([]string, len(row))
		for j, v := range row {
			if v == nil {
				rec[j] = ""
			} else {
				rec[j] = sanitizeCSVCell(fmt.Sprint(v))
			}
			approxBytes += len(rec[j]) + 1
		}
		if approxBytes > maxExportBytes {
			return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
		}
		if err := w.Write(rec); err != nil {
			return "", err
		}
		if i&255 == 255 {
			w.Flush()
			if buf.Len() > maxExportBytes {
				return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
			}
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return "", err
	}
	if buf.Len() > maxExportBytes {
		return "", fmt.Errorf("CSV export exceeds %d MiB limit", maxExportBytes>>20)
	}
	return buf.String(), nil
}

// ExportJSON serializes a QueryResult as a pretty JSON array of objects.
func ExportJSON(res QueryResult) (string, error) {
	if len(res.Rows) == 0 {
		return "[]", nil
	}
	var buf bytes.Buffer
	buf.WriteString("[\n")
	obj := make(map[string]any, len(res.Columns))
	for rIdx, row := range res.Rows {
		clear(obj)
		for i, col := range res.Columns {
			if i < len(row) {
				obj[col] = row[i]
			} else {
				obj[col] = nil
			}
		}
		data, err := json.MarshalIndent(obj, "  ", "  ")
		if err != nil {
			return "", err
		}
		if rIdx > 0 {
			buf.WriteString(",\n")
		}
		if buf.Len()+2+len(data)+2 > maxExportBytes {
			return "", fmt.Errorf("JSON export exceeds %d MiB limit", maxExportBytes>>20)
		}
		buf.WriteString("  ")
		buf.Write(data)
	}
	buf.WriteString("\n]")
	return buf.String(), nil
}
