package db

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxExplainPlanBytes = 8 << 20 // 8 MiB raw plan cap
	maxExplainPlanDepth = 64
)

// ExplainPlanNode represents a unified normalized query execution plan tree node
// across Postgres, MySQL/MariaDB, SQLite, and MSSQL.
type ExplainPlanNode struct {
	ID            string            `json:"id"`
	ParentID      string            `json:"parentId,omitempty"`
	Op            string            `json:"op"`
	Relation      string            `json:"relation,omitempty"`
	IndexName     string            `json:"indexName,omitempty"`
	Detail        string            `json:"detail,omitempty"`
	EstimatedCost *float64          `json:"estimatedCost,omitempty"`
	EstimatedRows *int64            `json:"estimatedRows,omitempty"`
	ActualRows    *int64            `json:"actualRows,omitempty"`
	ActualTimeMs  *float64          `json:"actualTimeMs,omitempty"`
	BuffersHit    *int64            `json:"buffersHit,omitempty"`
	BuffersRead   *int64            `json:"buffersRead,omitempty"`
	Warning       string            `json:"warning,omitempty"`
	Children      []ExplainPlanNode `json:"children,omitempty"`
}

// ExplainPlanResult holds raw and normalized hierarchical EXPLAIN output.
type ExplainPlanResult struct {
	Engine      string            `json:"engine"`
	Format      string            `json:"format"` // json | sqlite | xml | text
	Statement   string            `json:"statement"`
	RawPlan     string            `json:"rawPlan,omitempty"`
	Root        []ExplainPlanNode `json:"root"`
	Flat        []ExplainPlanNode `json:"flat"`
	TotalCost   *float64          `json:"totalCost,omitempty"`
	TotalTimeMs *float64          `json:"totalTimeMs,omitempty"`
	DurationMs  int64             `json:"durationMs"`
	Analyzed    bool              `json:"analyzed"`
	RolledBack  bool              `json:"rolledBack,omitempty"`
	Warnings    []string          `json:"warnings,omitempty"`
}

func parseFlexibleFloat(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case int:
		return float64(val), true
	case int64:
		return float64(val), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func parseFlexibleInt64(v any) (int64, bool) {
	switch val := v.(type) {
	case float64:
		return int64(val), true
	case int:
		return int64(val), true
	case int64:
		return val, true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func setOptFloat(dst **float64, v any) {
	if f, ok := parseFlexibleFloat(v); ok {
		*dst = &f
	}
}

func setOptInt64(dst **int64, v any) {
	if n, ok := parseFlexibleInt64(v); ok {
		*dst = &n
	}
}

func detectPlanNodeWarning(n *ExplainPlanNode) {
	if n == nil {
		return
	}
	upper := strings.ToUpper(n.Op)
	var reasons []string
	switch {
	case upper == "SEQ SCAN" || upper == "SCAN" || upper == "ALL" || strings.Contains(upper, "TABLE SCAN"):
		if n.Relation != "" {
			reasons = append(reasons, fmt.Sprintf("full table scan on %s", n.Relation))
		} else {
			reasons = append(reasons, "full table scan")
		}
	case strings.Contains(upper, "TEMP B-TREE"):
		reasons = append(reasons, "temporary B-tree sort/group")
	}
	if n.EstimatedRows != nil && n.ActualRows != nil && *n.EstimatedRows > 0 && *n.ActualRows > 0 {
		ratio := math.Max(float64(*n.ActualRows)/float64(*n.EstimatedRows), float64(*n.EstimatedRows)/float64(*n.ActualRows))
		if ratio >= 10 {
			reasons = append(reasons, fmt.Sprintf("row estimate off by %.0fx (est %d vs act %d)", ratio, *n.EstimatedRows, *n.ActualRows))
		}
	}
	if len(reasons) > 0 {
		n.Warning = strings.Join(reasons, "; ")
	}
}

func flattenExplainTree(roots []ExplainPlanNode) ([]ExplainPlanNode, []string) {
	flat := make([]ExplainPlanNode, 0, len(roots))
	var warnings []string
	var walk func(n ExplainPlanNode)
	walk = func(n ExplainPlanNode) {
		copyNode := n
		copyNode.Children = nil
		flat = append(flat, copyNode)
		if copyNode.Warning != "" {
			warnings = append(warnings, fmt.Sprintf("%s (%s): %s", copyNode.Op, copyNode.ID, copyNode.Warning))
		}
		for _, ch := range n.Children {
			walk(ch)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	return flat, warnings
}

// ExplainQueryPlan executes a safe EXPLAIN (or rollback-wrapped EXPLAIN ANALYZE when analyze=true)
// and normalizes output into ExplainPlanResult across Postgres, MySQL/MariaDB, SQLite, and MSSQL.
func (m *Manager) ExplainQueryPlan(ctx context.Context, conn store.DBConnection, password, sqlStr string, analyze, confirmProd bool) (ExplainPlanResult, error) {
	if analyze && IsProdEnv(conn.Env) && !confirmProd {
		return ExplainPlanResult{}, fmt.Errorf("blocked: EXPLAIN ANALYZE on production connection %q requires explicit confirmation", conn.Label)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	qCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return ExplainPlanResult{}, scrubErrSecret(err, password)
	}
	defer release()
	return ExplainQueryPlan(qCtx, handle, conn.Engine, sqlStr, analyze)
}

// ExplainQueryPlan executes a validated single-statement explain against handle.
func ExplainQueryPlan(ctx context.Context, handle *sql.DB, engine, sqlStr string, analyze bool) (ExplainPlanResult, error) {
	trimmed := strings.TrimSpace(sqlStr)
	if trimmed == "" {
		return ExplainPlanResult{}, fmt.Errorf("query is empty")
	}
	eng := strings.ToLower(strings.TrimSpace(engine))
	mode := sqlScanModeForDialect(NormalizeSQLDialect(eng))
	stmts, unclosed, _ := scanAndSplitSQLWithMode(trimmed, mode)
	if unclosed {
		return ExplainPlanResult{}, fmt.Errorf("blocked: SQL contains unterminated string literal or comment")
	}
	if len(stmts) != 1 {
		return ExplainPlanResult{}, fmt.Errorf("EXPLAIN supports a single SQL statement")
	}
	if err := ValidateQuery(trimmed, true, true); err != nil {
		return ExplainPlanResult{}, err
	}
	stmt := strings.TrimRight(trimmed, "; \t\r\n")
	if analyze && firstSQLVerb(stmt) == "EXPLAIN" {
		return ExplainPlanResult{}, fmt.Errorf("pass the underlying SELECT/WITH query without an EXPLAIN prefix")
	}

	if isMSSQL(eng) {
		return explainMSSQLPlan(ctx, handle, stmt, analyze)
	}

	if analyze {
		qp, err := ExplainQueryAnalyze(ctx, handle, eng, stmt)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		return convertQueryPlanToResult(qp), nil
	}
	qp, err := ExplainQuery(ctx, handle, eng, stmt)
	if err != nil {
		return ExplainPlanResult{}, err
	}
	return convertQueryPlanToResult(qp), nil
}

func convertQueryPlanToResult(qp QueryPlan) ExplainPlanResult {
	res := ExplainPlanResult{
		Engine:     qp.Engine,
		Format:     qp.Format,
		Statement:  qp.Statement,
		RawPlan:    qp.RawJSON,
		Root:       make([]ExplainPlanNode, 0),
		Flat:       make([]ExplainPlanNode, 0),
		DurationMs: qp.DurationMs,
		Analyzed:   qp.Analyzed,
		RolledBack: qp.RolledBack,
	}
	switch {
	case qp.Engine == "sqlite" && isSQLiteQueryPlanCols(qp.Columns):
		res.Format = "sqlite"
		res.Root = ParseSQLiteExplainRows(qp.RawRows)
		if qp.Analyzed && len(res.Root) > 0 && len(qp.Nodes) > 0 {
			res.Root[0].ActualRows = qp.Nodes[0].ActualRows
			res.Root[0].ActualTimeMs = qp.Nodes[0].ActualTimeMs
			res.TotalTimeMs = qp.Nodes[0].ActualTimeMs
		}
	case qp.Engine == "postgres" && qp.RawJSON != "":
		if roots, totalMs, err := ParsePostgresExplainJSON(qp.RawJSON); err == nil {
			res.Root = roots
			res.TotalTimeMs = totalMs
		}
	case isMySQLFamily(qp.Engine) && qp.RawJSON != "":
		if roots, err := ParseMySQLExplainJSON(qp.RawJSON); err == nil {
			res.Root = roots
		}
	}
	if len(res.Root) == 0 && len(qp.Nodes) > 0 {
		for _, n := range qp.Nodes {
			en := ExplainPlanNode{
				ID:            n.ID,
				ParentID:      n.ParentID,
				Op:            n.Op,
				Relation:      n.Relation,
				Detail:        n.Detail,
				EstimatedCost: n.Cost,
				EstimatedRows: n.Rows,
				ActualRows:    n.ActualRows,
				ActualTimeMs:  n.ActualTimeMs,
			}
			detectPlanNodeWarning(&en)
			res.Root = append(res.Root, en)
		}
	}
	res.Flat, res.Warnings = flattenExplainTree(res.Root)
	if len(res.Root) > 0 {
		res.TotalCost = res.Root[0].EstimatedCost
		if res.TotalTimeMs == nil {
			res.TotalTimeMs = res.Root[0].ActualTimeMs
		}
	}
	return res
}
