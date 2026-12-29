package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxTableFilters   = 16
	maxTableSorts     = 8
	maxRawWhereLength = 4096
)

// TableFilter describes a single parameterized WHERE predicate for table browsing.
type TableFilter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value,omitempty"`
}

// TableSortSpec describes a single ORDER BY directive for multi-column sorting.
type TableSortSpec struct {
	Column string `json:"column"`
	Dir    string `json:"dir,omitempty"` // ASC | DESC
}

// TablePreviewOptions configures sorted, filtered, paginated table previews.
type TablePreviewOptions struct {
	Database          string          `json:"database,omitempty"`
	SortCol           string          `json:"sortCol,omitempty"`
	SortDir           string          `json:"sortDir,omitempty"` // ASC | DESC
	Sorts             []TableSortSpec `json:"sorts,omitempty"`
	Filters           []TableFilter   `json:"filters,omitempty"`
	RawWhere          string          `json:"rawWhere,omitempty"`
	IncludeTotalCount bool            `json:"includeTotalCount,omitempty"`
	Limit             int             `json:"limit,omitempty"`
	Offset            int             `json:"offset,omitempty"`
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

var dangerousWhereKeywords = map[string]bool{
	"INSERT":    true,
	"UPDATE":    true,
	"DELETE":    true,
	"DROP":      true,
	"ALTER":     true,
	"CREATE":    true,
	"TRUNCATE":  true,
	"GRANT":     true,
	"REVOKE":    true,
	"EXEC":      true,
	"EXECUTE":   true,
	"LOAD_FILE": true,
}

func normalizeFilterOp(raw string) (string, error) {
	norm := strings.Join(strings.Fields(strings.ToUpper(strings.TrimSpace(raw))), " ")
	op, ok := allowedFilterOps[norm]
	if !ok {
		return "", fmt.Errorf("unsupported filter operator %q", raw)
	}
	return op, nil
}

// ValidateWhereClause validates a user-supplied SQL WHERE fragment (without the leading WHERE keyword).
// It rejects semicolons, SQL comments (--, /*, */), unbalanced quotes or parentheses, NUL bytes,
// and mutating/dangerous SQL keywords outside quoted strings or identifiers.
func ValidateWhereClause(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if len(trimmed) > maxRawWhereLength {
		return fmt.Errorf("WHERE clause exceeds maximum length of %d characters", maxRawWhereLength)
	}
	if strings.IndexByte(trimmed, 0) >= 0 {
		return fmt.Errorf("WHERE clause contains NUL byte")
	}

	var (
		inSingle   bool
		inDouble   bool
		inBacktick bool
		parenDepth int
		prevToken  string
	)

	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		var next byte
		if i+1 < len(trimmed) {
			next = trimmed[i+1]
		}

		if inSingle {
			if ch == '\\' {
				return fmt.Errorf("WHERE clause must not contain backslashes inside single-quoted strings")
			}
			if ch == '\'' {
				if next == '\'' {
					i++
					continue
				}
				inSingle = false
			}
			continue
		}
		if inDouble {
			if ch == '\\' {
				return fmt.Errorf("WHERE clause must not contain backslashes inside double-quoted strings")
			}
			if ch == '"' {
				if next == '"' {
					i++
					continue
				}
				inDouble = false
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				if next == '`' {
					i++
					continue
				}
				inBacktick = false
			}
			continue
		}

		switch ch {
		case ';':
			return fmt.Errorf("WHERE clause must not contain semicolons")
		case '-':
			if next == '-' {
				return fmt.Errorf("WHERE clause must not contain SQL line comments (--)")
			}
		case '/':
			if next == '*' {
				return fmt.Errorf("WHERE clause must not contain SQL block comments (/*)")
			}
		case '*':
			if next == '/' {
				return fmt.Errorf("WHERE clause must not contain SQL block comment terminators (*/)")
			}
		case '#':
			return fmt.Errorf("WHERE clause must not contain SQL comments (#)")
		case '\'':
			inSingle = true
			continue
		case '"':
			inDouble = true
			continue
		case '`':
			inBacktick = true
			continue
		case '(':
			parenDepth++
			prevToken = "("
			continue
		case ')':
			parenDepth--
			if parenDepth < 0 {
				return fmt.Errorf("WHERE clause has unbalanced closing parenthesis")
			}
			prevToken = ")"
			continue
		case ' ', '\t', '\r', '\n':
			continue
		}

		if isIdentByte(ch) {
			start := i
			for i+1 < len(trimmed) && isIdentByte(trimmed[i+1]) {
				i++
			}
			tok := strings.ToUpper(trimmed[start : i+1])
			if dangerousWhereKeywords[tok] {
				return fmt.Errorf("WHERE clause contains disallowed keyword %q", tok)
			}
			if prevToken == "INTO" && (tok == "OUTFILE" || tok == "DUMPFILE") {
				return fmt.Errorf("WHERE clause contains disallowed phrase \"INTO %s\"", tok)
			}
			prevToken = tok
			continue
		}
		prevToken = string(ch)
	}

	if inSingle {
		return fmt.Errorf("WHERE clause has unbalanced single quote")
	}
	if inDouble {
		return fmt.Errorf("WHERE clause has unbalanced double quote")
	}
	if inBacktick {
		return fmt.Errorf("WHERE clause has unbalanced backtick")
	}
	if parenDepth != 0 {
		return fmt.Errorf("WHERE clause has unbalanced parentheses")
	}
	if err := ValidateQuery("SELECT 1 FROM dev0_filter_probe WHERE ("+trimmed+")", true, true); err != nil {
		return fmt.Errorf("WHERE clause failed SQL guard validation: %w", err)
	}
	return nil
}

func buildPreviewWhereParts(eng string, opts TablePreviewOptions) ([]string, []any, error) {
	if len(opts.Filters) > maxTableFilters {
		return nil, nil, fmt.Errorf("too many filters (max %d)", maxTableFilters)
	}

	var (
		whereParts []string
		args       []any
		argIdx     = 1
	)
	for _, f := range opts.Filters {
		col := strings.TrimSpace(f.Column)
		if col == "" {
			return nil, nil, fmt.Errorf("filter column is required")
		}
		qCol, qerr := quoteIdent(eng, col)
		if qerr != nil {
			return nil, nil, qerr
		}
		op, oerr := normalizeFilterOp(f.Op)
		if oerr != nil {
			return nil, nil, oerr
		}
		switch op {
		case "IS NULL", "IS NOT NULL":
			whereParts = append(whereParts, fmt.Sprintf("%s %s", qCol, op))
		case "ILIKE":
			if strings.IndexByte(f.Value, 0) >= 0 {
				return nil, nil, fmt.Errorf("filter value contains NUL byte")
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
				return nil, nil, fmt.Errorf("filter value contains NUL byte")
			}
			ph := placeholder(eng, argIdx)
			argIdx++
			whereParts = append(whereParts, fmt.Sprintf("%s %s %s", qCol, op, ph))
			args = append(args, f.Value)
		}
	}

	rawWhere := strings.TrimSpace(opts.RawWhere)
	if rawWhere != "" {
		if err := ValidateWhereClause(rawWhere); err != nil {
			return nil, nil, err
		}
		whereParts = append(whereParts, "("+rawWhere+")")
	}

	return whereParts, args, nil
}

func buildPreviewOrderParts(eng string, opts TablePreviewOptions) ([]string, error) {
	sorts := opts.Sorts
	if len(sorts) == 0 && strings.TrimSpace(opts.SortCol) != "" {
		sorts = []TableSortSpec{{Column: opts.SortCol, Dir: opts.SortDir}}
	}
	if len(sorts) > maxTableSorts {
		return nil, fmt.Errorf("too many sort columns (max %d)", maxTableSorts)
	}
	parts := make([]string, 0, len(sorts))
	for _, s := range sorts {
		col := strings.TrimSpace(s.Column)
		if col == "" {
			continue
		}
		qCol, err := quoteIdent(eng, col)
		if err != nil {
			return nil, err
		}
		dir := strings.ToUpper(strings.TrimSpace(s.Dir))
		if dir == "" {
			dir = "ASC"
		}
		if dir != "ASC" && dir != "DESC" {
			return nil, fmt.Errorf("unsupported sort direction %q", s.Dir)
		}
		parts = append(parts, fmt.Sprintf("%s %s", qCol, dir))
	}
	return parts, nil
}

// BuildPreviewTableSQL constructs a strictly parameterized SELECT statement for table browsing.
// Table and column names are validated via quoteTableIdent/quoteIdent, operators and sort direction
// are strictly allowlisted, RawWhere is validated by ValidateWhereClause, and filter values are
// returned exclusively as bind arguments.
func BuildPreviewTableSQL(engine, table string, opts TablePreviewOptions) (string, []any, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", nil, err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", nil, err
	}
	whereParts, args, err := buildPreviewWhereParts(eng, opts)
	if err != nil {
		return "", nil, err
	}
	orderParts, err := buildPreviewOrderParts(eng, opts)
	if err != nil {
		return "", nil, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "SELECT * FROM %s", qTbl)
	if len(whereParts) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(whereParts, " AND "))
	}
	if len(orderParts) > 0 {
		b.WriteString(" ORDER BY ")
		b.WriteString(strings.Join(orderParts, ", "))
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
	if eng == "mssql" {
		if len(orderParts) == 0 {
			b.WriteString(" ORDER BY (SELECT NULL)")
		}
		fmt.Fprintf(&b, " OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", offset, limit)
		return b.String(), args, nil
	}
	fmt.Fprintf(&b, " LIMIT %d OFFSET %d", limit, offset)
	return b.String(), args, nil
}

func buildPreviewCountSQL(engine, table string, opts TablePreviewOptions) (string, []any, error) {
	eng, err := normalizeDDLEngine(engine)
	if err != nil {
		return "", nil, err
	}
	qTbl, err := quoteTableIdent(eng, strings.TrimSpace(table))
	if err != nil {
		return "", nil, err
	}
	whereParts, args, err := buildPreviewWhereParts(eng, opts)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "SELECT COUNT(*) FROM %s", qTbl)
	if len(whereParts) > 0 {
		b.WriteString(" WHERE ")
		b.WriteString(strings.Join(whereParts, " AND "))
	}
	return b.String(), args, nil
}

// PreviewTableWithOptions runs a sorted, parameterized-filter preview against table.
func (m *Manager) PreviewTableWithOptions(conn store.DBConnection, password, table string, opts TablePreviewOptions) (QueryResult, error) {
	stmt, args, err := BuildPreviewTableSQL(conn.Engine, table, opts)
	if err != nil {
		return QueryResult{}, err
	}
	conn = WithDatabase(conn, opts.Database)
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
		return QueryResult{}, scrubErrSecret(err, password)
	}
	if opts.IncludeTotalCount {
		countStmt, countArgs, cerr := buildPreviewCountSQL(conn.Engine, table, opts)
		if cerr != nil {
			return QueryResult{}, cerr
		}
		var total int64
		if qerr := handle.QueryRowContext(ctx, countStmt, countArgs...).Scan(&total); qerr != nil {
			return QueryResult{}, scrubErrSecret(qerr, password)
		}
		res.TotalCount = &total
	}
	res.DurationMs = time.Since(start).Milliseconds()
	res.ExecutedSQL = stmt
	return res, nil
}
