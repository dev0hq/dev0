package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const maxTableFilters = 16

// TableFilter describes a single parameterized WHERE predicate for table browsing.
type TableFilter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`
}

// TablePreviewOptions configures sorted, filtered, paginated table previews.
type TablePreviewOptions struct {
	SortCol string        `json:"sortCol,omitempty"`
	SortDir string        `json:"sortDir,omitempty"` // ASC | DESC
	Filters []TableFilter `json:"filters,omitempty"`
	Limit   int           `json:"limit,omitempty"`
	Offset  int           `json:"offset,omitempty"`
}

var allowedFilterOps = map[string]string{
	"=":           "=",
	"!=":          "!=",
	"<>":          "!=",
	"<":           "<",
	"<=":          "<=",
	">":           ">",
	">=":          ">=",
	"LIKE":        "LIKE",
	"ILIKE":       "ILIKE",
	"IS NULL":     "IS NULL",
	"IS NOT NULL": "IS NOT NULL",
}

func normalizeFilterOp(raw string) (string, error) {
	norm := strings.Join(strings.Fields(strings.ToUpper(strings.TrimSpace(raw))), " ")
	op, ok := allowedFilterOps[norm]
	if !ok {
		return "", fmt.Errorf("unsupported filter operator %q", raw)
	}
	return op, nil
}

// BuildPreviewTableSQL constructs a strictly parameterized SELECT statement for table browsing.
// Table and column names are validated via quoteTableIdent/quoteIdent, operators and sort direction
// are strictly allowlisted, and filter values are returned exclusively as bind arguments.
func BuildPreviewTableSQL(engine, table string, opts TablePreviewOptions) (string, []any, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", nil, err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", nil, err
	}
	if len(opts.Filters) > maxTableFilters {
		return "", nil, fmt.Errorf("too many filters (max %d)", maxTableFilters)
	}

	var (
		whereParts []string
		args       []any
		argIdx     = 1
	)
	for _, f := range opts.Filters {
		col := strings.TrimSpace(f.Column)
		if col == "" {
			return "", nil, fmt.Errorf("filter column is required")
		}
		qCol, qerr := quoteIdent(eng, col)
		if qerr != nil {
			return "", nil, qerr
		}
		op, oerr := normalizeFilterOp(f.Op)
		if oerr != nil {
			return "", nil, oerr
		}
		switch op {
		case "IS NULL", "IS NOT NULL":
			whereParts = append(whereParts, fmt.Sprintf("%s %s", qCol, op))
		case "ILIKE":
			if strings.IndexByte(f.Value, 0) >= 0 {
				return "", nil, fmt.Errorf("filter value contains NUL byte")
			}
			ph := placeholder(eng, argIdx)
			argIdx++
			if eng == "postgres" {
				whereParts = append(whereParts, fmt.Sprintf("%s ILIKE %s", qCol, ph))
			} else {
				whereParts = append(whereParts, fmt.Sprintf("LOWER(%s) LIKE LOWER(%s)", qCol, ph))
			}
			args = append(args, f.Value)
		default:
			if strings.IndexByte(f.Value, 0) >= 0 {
				return "", nil, fmt.Errorf("filter value contains NUL byte")
			}
			ph := placeholder(eng, argIdx)
			argIdx++
			whereParts = append(whereParts, fmt.Sprintf("%s %s %s", qCol, op, ph))
			args = append(args, f.Value)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "SELECT * FROM %s", qTbl)
	if len(whereParts) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(whereParts, " AND "))
	}

	sortCol := strings.TrimSpace(opts.SortCol)
	if sortCol != "" {
		qSort, qerr := quoteIdent(eng, sortCol)
		if qerr != nil {
			return "", nil, qerr
		}
		dir := strings.ToUpper(strings.TrimSpace(opts.SortDir))
		if dir == "" {
			dir = "ASC"
		}
		if dir != "ASC" && dir != "DESC" {
			return "", nil, fmt.Errorf("unsupported sort direction %q", opts.SortDir)
		}
		fmt.Fprintf(&b, " ORDER BY %s %s", qSort, dir)
	}

	limit := opts.Limit
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	offset := opts.Offset
	if offset < 0 {
		offset = 0
	}
	fmt.Fprintf(&b, " LIMIT %d OFFSET %d", limit, offset)
	return b.String(), args, nil
}

// PreviewTableWithOptions runs a sorted, parameterized-filter preview against table.
func (m *Manager) PreviewTableWithOptions(conn store.DBConnection, password, table string, opts TablePreviewOptions) (QueryResult, error) {
	stmt, args, err := BuildPreviewTableSQL(conn.Engine, table, opts)
	if err != nil {
		return QueryResult{}, err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return QueryResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), NormalizeQueryTimeout(defaultQueryTimeoutSec))
	defer cancel()

	start := time.Now()
	res, err := queryAllResultSetsWithArgs(ctx, handle, stmt, args...)
	if err != nil {
		return QueryResult{}, err
	}
	res.DurationMs = time.Since(start).Milliseconds()
	res.ExecutedSQL = stmt
	return res, nil
}
