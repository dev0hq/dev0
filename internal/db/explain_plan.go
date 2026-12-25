package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

func isProdEnv(env string) bool {
	e := strings.ToLower(strings.TrimSpace(env))
	return e == "production" || e == "prod"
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

// ParsePostgresExplainJSON parses Postgres EXPLAIN (FORMAT JSON) and EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)
// into a normalized ExplainPlanNode tree plus optional total execution time in ms.
func ParsePostgresExplainJSON(raw string) ([]ExplainPlanNode, *float64, error) {
	if len(raw) > maxExplainPlanBytes {
		return nil, nil, fmt.Errorf("explain plan exceeds %d MiB cap", maxExplainPlanBytes>>20)
	}
	var entries []map[string]any
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return nil, nil, fmt.Errorf("parse postgres explain json: %w", err)
	}
	seq := 0
	var walk func(m map[string]any, parentID string, depth int) (ExplainPlanNode, error)
	walk = func(m map[string]any, parentID string, depth int) (ExplainPlanNode, error) {
		if depth > maxExplainPlanDepth {
			return ExplainPlanNode{}, fmt.Errorf("explain plan nesting exceeds limit (%d)", maxExplainPlanDepth)
		}
		seq++
		id := strconv.Itoa(seq)
		op, _ := m["Node Type"].(string)
		if op == "" {
			op = "Plan"
		}
		rel, _ := m["Relation Name"].(string)
		if alias, ok := m["Alias"].(string); ok && alias != "" && alias != rel {
			if rel != "" {
				rel = rel + " (" + alias + ")"
			} else {
				rel = alias
			}
		}
		idxName, _ := m["Index Name"].(string)
		n := ExplainPlanNode{
			ID:        id,
			ParentID:  parentID,
			Op:        op,
			Relation:  rel,
			IndexName: idxName,
		}
		setOptFloat(&n.EstimatedCost, m["Total Cost"])
		setOptInt64(&n.EstimatedRows, m["Plan Rows"])
		setOptInt64(&n.ActualRows, m["Actual Rows"])
		setOptFloat(&n.ActualTimeMs, m["Actual Total Time"])
		setOptInt64(&n.BuffersHit, m["Shared Hit Blocks"])
		setOptInt64(&n.BuffersRead, m["Shared Read Blocks"])
		var details []string
		for _, k := range []string{"Index Cond", "Filter", "Hash Cond", "Join Type", "Sort Key"} {
			if v, ok := m[k]; ok && v != nil {
				details = append(details, fmt.Sprintf("%s: %v", k, v))
			}
		}
		n.Detail = strings.Join(details, " · ")
		detectPlanNodeWarning(&n)
		if children, ok := m["Plans"].([]any); ok {
			for _, ch := range children {
				cm, ok := ch.(map[string]any)
				if !ok {
					continue
				}
				childNode, err := walk(cm, id, depth+1)
				if err != nil {
					return ExplainPlanNode{}, err
				}
				n.Children = append(n.Children, childNode)
			}
		}
		return n, nil
	}

	var roots []ExplainPlanNode
	var totalTime *float64
	for _, entry := range entries {
		if t, ok := parseFlexibleFloat(entry["Execution Time"]); ok {
			tt := t
			totalTime = &tt
		}
		if rootMap, ok := entry["Plan"].(map[string]any); ok {
			rn, err := walk(rootMap, "", 0)
			if err != nil {
				return nil, nil, err
			}
			roots = append(roots, rn)
		}
	}
	return roots, totalTime, nil
}

// ParseMySQLExplainJSON parses MySQL and MariaDB EXPLAIN FORMAT=JSON output into an ExplainPlanNode tree.
func ParseMySQLExplainJSON(raw string) ([]ExplainPlanNode, error) {
	if len(raw) > maxExplainPlanBytes {
		return nil, fmt.Errorf("explain plan exceeds %d MiB cap", maxExplainPlanBytes>>20)
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(raw), &root); err != nil {
		return nil, fmt.Errorf("parse mysql explain json: %w", err)
	}
	seq := 0
	var walk func(obj map[string]any, parentID string, depth int) ([]ExplainPlanNode, error)
	walk = func(obj map[string]any, parentID string, depth int) ([]ExplainPlanNode, error) {
		if obj == nil {
			return nil, nil
		}
		if depth > maxExplainPlanDepth {
			return nil, fmt.Errorf("explain plan nesting exceeds limit (%d)", maxExplainPlanDepth)
		}
		var out []ExplainPlanNode
		if qb, ok := obj["query_block"].(map[string]any); ok {
			seq++
			id := strconv.Itoa(seq)
			node := ExplainPlanNode{ID: id, ParentID: parentID, Op: "QUERY BLOCK"}
			if ci, ok := qb["cost_info"].(map[string]any); ok {
				if f, ok := parseFlexibleFloat(ci["query_cost"]); ok {
					node.EstimatedCost = &f
				}
			}
			ch, err := walk(qb, id, depth+1)
			if err != nil {
				return nil, err
			}
			node.Children = ch
			out = append(out, node)
			return out, nil
		}
		if tbl, ok := obj["table"].(map[string]any); ok {
			seq++
			id := strconv.Itoa(seq)
			name, _ := tbl["table_name"].(string)
			access, _ := tbl["access_type"].(string)
			op := "TABLE"
			if access != "" {
				op = strings.ToUpper(access)
			}
			node := ExplainPlanNode{
				ID:       id,
				ParentID: parentID,
				Op:       op,
				Relation: name,
			}
			if k, ok := tbl["key"].(string); ok && k != "" {
				node.IndexName = k
			}
			if r, ok := parseFlexibleInt64(tbl["rows_examined_per_scan"]); ok {
				node.EstimatedRows = &r
			} else if r, ok := parseFlexibleInt64(tbl["rows"]); ok {
				node.EstimatedRows = &r
			}
			if ci, ok := tbl["cost_info"].(map[string]any); ok {
				if f, ok := parseFlexibleFloat(ci["read_cost"]); ok {
					node.EstimatedCost = &f
				}
			}
			var details []string
			if ac, ok := tbl["attached_condition"].(string); ok && ac != "" {
				details = append(details, "filter: "+ac)
			}
			node.Detail = strings.Join(details, " · ")
			detectPlanNodeWarning(&node)
			if mat, ok := tbl["materialized_from_subquery"].(map[string]any); ok {
				ch, err := walk(mat, id, depth+1)
				if err != nil {
					return nil, err
				}
				node.Children = append(node.Children, ch...)
			}
			out = append(out, node)
			return out, nil
		}
		walkSlice := func(items []any) ([]ExplainPlanNode, error) {
			var res []ExplainPlanNode
			for _, item := range items {
				im, ok := item.(map[string]any)
				if !ok {
					continue
				}
				ch, err := walk(im, parentID, depth+1)
				if err != nil {
					return nil, err
				}
				res = append(res, ch...)
			}
			return res, nil
		}
		for _, k := range []string{"nested_loop", "query_specifications", "attached_subqueries"} {
			if items, ok := obj[k].([]any); ok {
				ch, err := walkSlice(items)
				if err != nil {
					return nil, err
				}
				out = append(out, ch...)
			}
		}
		for _, k := range []string{"ordering_operation", "grouping_operation", "duplicates_removal", "union_result"} {
			if sub, ok := obj[k].(map[string]any); ok {
				seq++
				id := strconv.Itoa(seq)
				node := ExplainPlanNode{ID: id, ParentID: parentID, Op: strings.ToUpper(strings.ReplaceAll(k, "_", " "))}
				ch, err := walk(sub, id, depth+1)
				if err != nil {
					return nil, err
				}
				node.Children = ch
				out = append(out, node)
			}
		}
		return out, nil
	}
	return walk(root, "", 0)
}

func extractSQLiteIndexName(detail string) string {
	upper := strings.ToUpper(detail)
	for _, marker := range []string{"USING COVERING INDEX ", "USING INDEX "} {
		if idx := strings.Index(upper, marker); idx >= 0 {
			rest := strings.TrimSpace(detail[idx+len(marker):])
			if fields := strings.Fields(rest); len(fields) > 0 {
				return strings.Trim(fields[0], "()")
			}
		}
	}
	return ""
}

// ParseSQLiteExplainRows converts SQLite EXPLAIN QUERY PLAN rows into a hierarchical tree.
func ParseSQLiteExplainRows(rows [][]any) []ExplainPlanNode {
	nodes := make([]ExplainPlanNode, 0, len(rows))
	idxByID := make(map[string]int, len(rows))
	for _, r := range rows {
		if len(r) < 4 {
			continue
		}
		id := fmt.Sprint(r[0])
		parent := fmt.Sprint(r[1])
		if parent == "0" {
			parent = ""
		}
		detail := fmt.Sprint(r[3])
		op, rel := parseSQLiteDetail(detail)
		n := ExplainPlanNode{
			ID:        id,
			ParentID:  parent,
			Op:        op,
			Relation:  rel,
			IndexName: extractSQLiteIndexName(detail),
			Detail:    detail,
		}
		detectPlanNodeWarning(&n)
		idxByID[id] = len(nodes)
		nodes = append(nodes, n)
	}
	// Build tree bottom-up using index slices so nested children preserve order.
	childIDs := make(map[string][]int)
	var rootIdxs []int
	for i, n := range nodes {
		if n.ParentID == "" {
			rootIdxs = append(rootIdxs, i)
		} else if _, ok := idxByID[n.ParentID]; ok {
			childIDs[n.ParentID] = append(childIDs[n.ParentID], i)
		} else {
			rootIdxs = append(rootIdxs, i)
		}
	}
	var build func(i, depth int) ExplainPlanNode
	build = func(i, depth int) ExplainPlanNode {
		n := nodes[i]
		if depth >= maxExplainPlanDepth {
			return n
		}
		for _, ci := range childIDs[n.ID] {
			n.Children = append(n.Children, build(ci, depth+1))
		}
		return n
	}
	roots := make([]ExplainPlanNode, 0, len(rootIdxs))
	for _, ri := range rootIdxs {
		roots = append(roots, build(ri, 0))
	}
	return roots
}

type showPlanFrame struct {
	node     ExplainPlanNode
	logical  string
	children []*showPlanFrame
}

func (f *showPlanFrame) toNode() ExplainPlanNode {
	n := f.node
	if n.Op == "" {
		n.Op = f.logical
	}
	if n.Op == "" {
		n.Op = "RelOp"
	}
	if f.logical != "" && f.logical != n.Op {
		n.Detail = "logical: " + f.logical
	}
	detectPlanNodeWarning(&n)
	for _, ch := range f.children {
		n.Children = append(n.Children, ch.toNode())
	}
	return n
}

// ParseMSSQLShowPlanXML parses MSSQL SHOWPLAN_XML / STATISTICS XML output into a normalized ExplainPlanNode tree.
func ParseMSSQLShowPlanXML(rawXML string) ([]ExplainPlanNode, error) {
	if len(rawXML) > maxExplainPlanBytes {
		return nil, fmt.Errorf("showplan xml exceeds %d MiB cap", maxExplainPlanBytes>>20)
	}
	trimmed := strings.TrimSpace(rawXML)
	if trimmed == "" {
		return nil, fmt.Errorf("showplan xml is empty")
	}
	dec := xml.NewDecoder(strings.NewReader(trimmed))
	// go-mssqldb returns NVARCHAR ShowPlanXML as UTF-8 Go strings that retain encoding="utf-16".
	dec.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		cs := strings.ToLower(strings.TrimSpace(charset))
		if strings.HasPrefix(cs, "utf-16") && utf8.ValidString(trimmed) {
			return input, nil
		}
		return nil, fmt.Errorf("unsupported xml charset %q", charset)
	}
	var (
		stack []*showPlanFrame
		roots []*showPlanFrame
		seq   int
	)
	attrMap := func(attrs []xml.Attr) map[string]string {
		m := make(map[string]string, len(attrs))
		for _, a := range attrs {
			m[a.Name.Local] = a.Value
		}
		return m
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("parse mssql showplan xml: %w", err)
		}
		switch el := tok.(type) {
		case xml.StartElement:
			switch el.Name.Local {
			case "RelOp":
				if len(stack) >= maxExplainPlanDepth {
					return nil, fmt.Errorf("showplan xml nesting exceeds limit (%d)", maxExplainPlanDepth)
				}
				attrs := attrMap(el.Attr)
				seq++
				id := attrs["NodeId"]
				if id == "" {
					id = strconv.Itoa(seq)
				}
				frame := &showPlanFrame{
					node:    ExplainPlanNode{ID: id, Op: attrs["PhysicalOp"]},
					logical: attrs["LogicalOp"],
				}
				if v, ok := parseFlexibleFloat(attrs["EstimateRows"]); ok {
					n := int64(math.Round(v))
					frame.node.EstimatedRows = &n
				}
				setOptFloat(&frame.node.EstimatedCost, attrs["EstimatedTotalSubtreeCost"])
				if len(stack) > 0 {
					parent := stack[len(stack)-1]
					frame.node.ParentID = parent.node.ID
					parent.children = append(parent.children, frame)
				} else {
					roots = append(roots, frame)
				}
				stack = append(stack, frame)
			case "Object":
				if len(stack) > 0 {
					cur := &stack[len(stack)-1].node
					attrs := attrMap(el.Attr)
					if cur.Relation == "" && attrs["Table"] != "" {
						cur.Relation = strings.Trim(attrs["Table"], "[]")
					}
					if cur.IndexName == "" && attrs["Index"] != "" {
						cur.IndexName = strings.Trim(attrs["Index"], "[]")
					}
				}
			case "RunTimeCountersPerThread":
				if len(stack) > 0 {
					cur := &stack[len(stack)-1].node
					attrs := attrMap(el.Attr)
					if v, ok := parseFlexibleInt64(attrs["ActualRows"]); ok {
						if cur.ActualRows == nil {
							cur.ActualRows = &v
						} else {
							sum := *cur.ActualRows + v
							cur.ActualRows = &sum
						}
					}
					if v, ok := parseFlexibleFloat(attrs["ActualElapsedms"]); ok {
						if cur.ActualTimeMs == nil || v > *cur.ActualTimeMs {
							cur.ActualTimeMs = &v
						}
					}
				}
			}
		case xml.EndElement:
			if el.Name.Local == "RelOp" && len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	out := make([]ExplainPlanNode, 0, len(roots))
	for _, r := range roots {
		out = append(out, r.toNode())
	}
	return out, nil
}

// ExplainQueryPlan executes a safe EXPLAIN (or rollback-wrapped EXPLAIN ANALYZE when analyze=true)
// and normalizes output into ExplainPlanResult across Postgres, MySQL/MariaDB, SQLite, and MSSQL.
func (m *Manager) ExplainQueryPlan(ctx context.Context, conn store.DBConnection, password, sqlStr string, analyze, confirmProd bool) (ExplainPlanResult, error) {
	if analyze && isProdEnv(conn.Env) && !confirmProd {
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
	stmts, unclosed := scanAndSplitSQL(trimmed)
	if unclosed {
		return ExplainPlanResult{}, fmt.Errorf("blocked: SQL contains unterminated string literal or comment")
	}
	if len(stmts) != 1 {
		return ExplainPlanResult{}, fmt.Errorf("EXPLAIN supports a single SQL statement")
	}
	if err := ValidateQuery(trimmed, true, true); err != nil {
		return ExplainPlanResult{}, err
	}
	eng := strings.ToLower(strings.TrimSpace(engine))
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

func buildMSSQLPlanResult(stmt, rawXML string, started time.Time, analyze bool) (ExplainPlanResult, error) {
	roots, err := ParseMSSQLShowPlanXML(rawXML)
	if err != nil {
		return ExplainPlanResult{}, err
	}
	flat, warnings := flattenExplainTree(roots)
	res := ExplainPlanResult{
		Engine:     "mssql",
		Format:     "xml",
		Statement:  stmt,
		RawPlan:    rawXML,
		Root:       roots,
		Flat:       flat,
		DurationMs: time.Since(started).Milliseconds(),
		Analyzed:   analyze,
		RolledBack: analyze,
		Warnings:   warnings,
	}
	if len(roots) > 0 {
		res.TotalCost = roots[0].EstimatedCost
		if analyze {
			res.TotalTimeMs = roots[0].ActualTimeMs
		}
	}
	return res, nil
}

func explainMSSQLPlan(ctx context.Context, handle *sql.DB, stmt string, analyze bool) (ExplainPlanResult, error) {
	start := time.Now()
	sqlConn, err := handle.Conn(ctx)
	if err != nil {
		return ExplainPlanResult{}, fmt.Errorf("acquire mssql session for showplan: %w", err)
	}
	defer func() { _ = sqlConn.Close() }()

	if !analyze {
		if _, err := sqlConn.ExecContext(ctx, "SET SHOWPLAN_XML ON"); err != nil {
			return ExplainPlanResult{}, fmt.Errorf("enable SHOWPLAN_XML: %w", err)
		}
		defer func() { _, _ = sqlConn.ExecContext(context.Background(), "SET SHOWPLAN_XML OFF") }()

		rows, err := sqlConn.QueryContext(ctx, stmt)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		defer func() { _ = rows.Close() }()
		rawXML, err := collectXMLText(rows)
		if err != nil {
			return ExplainPlanResult{}, err
		}
		return buildMSSQLPlanResult(stmt, rawXML, start, false)
	}

	tx, err := sqlConn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if tx, err = sqlConn.BeginTx(ctx, nil); err != nil {
			return ExplainPlanResult{}, fmt.Errorf("begin rollback tx for STATISTICS XML: %w", err)
		}
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, "SET STATISTICS XML ON"); err != nil {
		return ExplainPlanResult{}, fmt.Errorf("enable STATISTICS XML: %w", err)
	}
	defer func() { _, _ = tx.ExecContext(context.Background(), "SET STATISTICS XML OFF") }()

	rows, err := tx.QueryContext(ctx, stmt)
	if err != nil {
		return ExplainPlanResult{}, err
	}
	defer func() { _ = rows.Close() }()
	var rawXML string
	for {
		if part, cerr := collectXMLText(rows); cerr == nil && strings.Contains(part, "ShowPlanXML") {
			rawXML = part
			break
		}
		if !rows.NextResultSet() {
			break
		}
	}
	return buildMSSQLPlanResult(stmt, rawXML, start, true)
}

func collectXMLText(rows *sql.Rows) (string, error) {
	var sb strings.Builder
	for rows.Next() {
		var chunk sql.NullString
		if err := rows.Scan(&chunk); err != nil {
			return "", err
		}
		if chunk.Valid {
			if sb.Len()+len(chunk.String) > maxExplainPlanBytes {
				return "", fmt.Errorf("showplan xml exceeds %d MiB cap", maxExplainPlanBytes>>20)
			}
			sb.WriteString(chunk.String)
		}
	}
	return sb.String(), rows.Err()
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
