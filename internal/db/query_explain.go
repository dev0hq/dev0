package db

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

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
