package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultFKLookupLimit = 25
	maxFKLookupLimit     = 50
)

// FKLookupOption represents one selectable referenced row returned by LookupFKValues.
type FKLookupOption struct {
	Value any    `json:"value"`
	Label string `json:"label"`
}

// FKLookupRequest configures a capped, parameterized foreign-key value lookup.
type FKLookupRequest struct {
	RefTable  string `json:"refTable"`
	RefColumn string `json:"refColumn"`
	LabelCol  string `json:"labelCol,omitempty"`
	Search    string `json:"search,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Database  string `json:"database,omitempty"`
}

// FKLookupResult returns selectable foreign-key values capped at 50 rows.
type FKLookupResult struct {
	RefTable  string           `json:"refTable"`
	RefColumn string           `json:"refColumn"`
	LabelCol  string           `json:"labelCol,omitempty"`
	Options   []FKLookupOption `json:"options"`
	Truncated bool             `json:"truncated,omitempty"`
}

func normalizeFKLookupLimit(limit int) int {
	if limit <= 0 {
		return defaultFKLookupLimit
	}
	if limit > maxFKLookupLimit {
		return maxFKLookupLimit
	}
	return limit
}

// escapeLikeBang escapes '!', '%', and '_' for LIKE ... ESCAPE '!' across all SQL dialects
// without colliding with MySQL backslash string escaping rules.
func escapeLikeBang(raw string) string {
	r := strings.NewReplacer(
		"!", "!!",
		"%", "!%",
		"_", "!_",
	)
	return r.Replace(raw)
}

func fkCastTextExpr(engine, quotedCol string) string {
	eng := strings.ToLower(strings.TrimSpace(engine))
	switch eng {
	case "postgres":
		return fmt.Sprintf("CAST(%s AS TEXT)", quotedCol)
	case "mysql", "mariadb":
		return fmt.Sprintf("CAST(%s AS CHAR)", quotedCol)
	case "mssql":
		return fmt.Sprintf("CAST(%s AS NVARCHAR(4000))", quotedCol)
	default:
		return fmt.Sprintf("CAST(%s AS TEXT)", quotedCol)
	}
}

func buildFKLookupQuery(engine string, req FKLookupRequest) (string, []any, int, error) {
	eng := strings.ToLower(strings.TrimSpace(engine))
	switch eng {
	case "sqlite", "mysql", "mariadb", "postgres", "mssql":
	default:
		return "", nil, 0, fmt.Errorf("unsupported database engine %q", engine)
	}
	refTable := strings.TrimSpace(req.RefTable)
	refCol := strings.TrimSpace(req.RefColumn)
	labelCol := strings.TrimSpace(req.LabelCol)
	if refTable == "" || refCol == "" {
		return "", nil, 0, fmt.Errorf("refTable and refColumn are required")
	}

	qTbl, err := quoteTableIdent(eng, refTable)
	if err != nil {
		return "", nil, 0, err
	}
	qVal, err := quoteIdent(eng, refCol)
	if err != nil {
		return "", nil, 0, err
	}

	selectCols := qVal
	hasLabel := labelCol != "" && !strings.EqualFold(labelCol, refCol)
	var qLabel string
	if hasLabel {
		qLabel, err = quoteIdent(eng, labelCol)
		if err != nil {
			return "", nil, 0, err
		}
		selectCols = qVal + ", " + qLabel
	}

	limit := normalizeFKLookupLimit(req.Limit)
	fetchLimit := limit + 1
	search := strings.TrimSpace(req.Search)

	var (
		args   []any
		argIdx = 1
		where  string
	)
	nextPH := func() string {
		p := placeholder(eng, argIdx)
		argIdx++
		return p
	}

	var topClause string
	if isMSSQL(eng) {
		topClause = fmt.Sprintf("TOP (%s) ", nextPH())
		args = append(args, fetchLimit)
	}

	if search != "" {
		pattern := "%" + escapeLikeBang(search) + "%"
		valText := fkCastTextExpr(eng, qVal)
		if eng == "postgres" {
			p1 := nextPH()
			args = append(args, pattern)
			if hasLabel {
				lblText := fkCastTextExpr(eng, qLabel)
				where = fmt.Sprintf(" WHERE (%s ILIKE %s ESCAPE '!' OR %s ILIKE %s ESCAPE '!')", valText, p1, lblText, p1)
			} else {
				where = fmt.Sprintf(" WHERE %s ILIKE %s ESCAPE '!'", valText, p1)
			}
		} else if hasLabel {
			p1 := nextPH()
			p2 := nextPH()
			args = append(args, pattern, pattern)
			lblText := fkCastTextExpr(eng, qLabel)
			where = fmt.Sprintf(" WHERE (LOWER(%s) LIKE LOWER(%s) ESCAPE '!' OR LOWER(%s) LIKE LOWER(%s) ESCAPE '!')", valText, p1, lblText, p2)
		} else {
			p1 := nextPH()
			args = append(args, pattern)
			where = fmt.Sprintf(" WHERE LOWER(%s) LIKE LOWER(%s) ESCAPE '!'", valText, p1)
		}
	}

	var limitClause string
	if !isMSSQL(eng) {
		pLim := nextPH()
		args = append(args, fetchLimit)
		limitClause = " LIMIT " + pLim
	}

	query := fmt.Sprintf("SELECT %s%s FROM %s%s ORDER BY %s%s", topClause, selectCols, qTbl, where, qVal, limitClause)
	return query, args, limit, nil
}

func pickFKLabelColumn(cols []ColumnInfo, refCol string) string {
	preferred := []string{"name", "title", "label", "email", "slug", "username", "code", "description"}
	for _, want := range preferred {
		for _, c := range cols {
			if strings.EqualFold(c.Name, refCol) {
				continue
			}
			if strings.EqualFold(c.Name, want) {
				return c.Name
			}
		}
	}
	for _, c := range cols {
		if strings.EqualFold(c.Name, refCol) || c.PrimaryKey {
			continue
		}
		typ := strings.ToLower(c.Type)
		if strings.Contains(typ, "char") || strings.Contains(typ, "text") || strings.Contains(typ, "string") {
			return c.Name
		}
	}
	return ""
}

// LookupFKValues queries a referenced table for foreign-key autocomplete values.
// All filter terms and row limits are parameterized and strictly capped at 50 rows.
func (m *Manager) LookupFKValues(ctx context.Context, conn store.DBConnection, password string, req FKLookupRequest) (FKLookupResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	qCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	targetConn := WithDatabase(conn, req.Database)
	handle, release, err := m.acquire(targetConn, password)
	if err != nil {
		return FKLookupResult{}, scrubErrSecret(err, password)
	}
	defer release()

	effectiveReq := req
	if strings.TrimSpace(effectiveReq.LabelCol) == "" {
		if cols, derr := describeTableWithHandle(qCtx, handle, targetConn.Engine, req.RefTable); derr == nil {
			effectiveReq.LabelCol = pickFKLabelColumn(cols, req.RefColumn)
		}
	}

	query, args, limit, err := buildFKLookupQuery(targetConn.Engine, effectiveReq)
	if err != nil {
		return FKLookupResult{}, err
	}

	rows, err := handle.QueryContext(qCtx, query, args...)
	if err != nil {
		return FKLookupResult{}, scrubErrSecret(err, password)
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return FKLookupResult{}, err
	}
	hasLabel := len(cols) >= 2
	out := make([]FKLookupOption, 0, min(limit, 16))
	truncated := false
	for rows.Next() {
		if len(out) >= limit {
			truncated = true
			break
		}
		var rawVal, rawLbl any
		if hasLabel {
			if err := rows.Scan(&rawVal, &rawLbl); err != nil {
				return FKLookupResult{}, err
			}
		} else {
			if err := rows.Scan(&rawVal); err != nil {
				return FKLookupResult{}, err
			}
		}
		val := normalizeFKCell(rawVal)
		lbl := formatFKLabel(val, normalizeFKCell(rawLbl))
		out = append(out, FKLookupOption{Value: val, Label: lbl})
	}
	if err := rows.Err(); err != nil {
		return FKLookupResult{}, err
	}
	return FKLookupResult{
		RefTable:  strings.TrimSpace(effectiveReq.RefTable),
		RefColumn: strings.TrimSpace(effectiveReq.RefColumn),
		LabelCol:  strings.TrimSpace(effectiveReq.LabelCol),
		Options:   out,
		Truncated: truncated,
	}, nil
}

func normalizeFKCell(v any) any {
	if b, ok := v.([]byte); ok {
		if len(b) > 512 {
			return string(b[:512]) + "..."
		}
		return string(b)
	}
	if s, ok := v.(string); ok && len(s) > 512 {
		return s[:512] + "..."
	}
	return v
}

func formatFKLabel(val, lbl any) string {
	valStr := ""
	if val != nil {
		valStr = fmt.Sprint(val)
	}
	if lbl == nil {
		return valStr
	}
	lblStr := strings.TrimSpace(fmt.Sprint(lbl))
	if lblStr == "" || lblStr == valStr {
		return valStr
	}
	return lblStr
}
