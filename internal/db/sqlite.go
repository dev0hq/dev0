package db

import (
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/store"

	_ "modernc.org/sqlite"
)

func buildSQLiteURI(filePath string, readOnly bool) (string, error) {
	trimmed := strings.TrimSpace(filePath)
	if trimmed == "" {
		return "", fmt.Errorf("SQLite connection requires filePath")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "file:") {
		return "", fmt.Errorf("SQLite filePath must be a filesystem path, not a file: URI")
	}
	if strings.ContainsAny(trimmed, "?#\x00") {
		return "", fmt.Errorf("SQLite filePath contains disallowed URI characters")
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve SQLite path: %w", err)
	}
	slash := filepath.ToSlash(abs)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	rawQuery := "_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if readOnly {
		rawQuery = "mode=ro&_pragma=query_only(ON)&" + rawQuery
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slash,
		RawQuery: rawQuery,
	}
	return u.String(), nil
}

func openSQLite(conn store.DBConnection, _ string, _ DialFunc) (*sql.DB, error) {
	dsn, err := buildSQLiteURI(conn.FilePath, conn.ReadOnly)
	if err != nil {
		return nil, err
	}
	h, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	h.SetMaxOpenConns(1)
	return h, nil
}

func isSQLiteQueryPlanCols(cols []string) bool {
	if len(cols) < 4 {
		return false
	}
	return strings.EqualFold(cols[0], "id") &&
		strings.EqualFold(cols[1], "parent") &&
		strings.EqualFold(cols[3], "detail")
}

func parseSQLitePlanRows(rows [][]any) []PlanNode {
	nodes := make([]PlanNode, 0, len(rows))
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
		nodes = append(nodes, PlanNode{
			ID:       id,
			ParentID: parent,
			Op:       op,
			Relation: rel,
			Detail:   detail,
		})
	}
	return nodes
}

func parseSQLiteDetail(detail string) (op, relation string) {
	fields := strings.Fields(detail)
	if len(fields) == 0 {
		return "STEP", ""
	}
	upper0 := strings.ToUpper(fields[0])
	switch upper0 {
	case "SCAN":
		if len(fields) >= 2 {
			rel := fields[1]
			if strings.EqualFold(rel, "TABLE") && len(fields) >= 3 {
				rel = fields[2]
			}
			return "SCAN", rel
		}
		return "SCAN", ""
	case "SEARCH":
		if len(fields) >= 2 {
			rel := fields[1]
			if strings.EqualFold(rel, "TABLE") && len(fields) >= 3 {
				rel = fields[2]
			}
			return "SEARCH", rel
		}
		return "SEARCH", ""
	case "USE":
		if len(fields) >= 3 {
			return strings.ToUpper(strings.Join(fields[:3], " ")), ""
		}
		return upper0, ""
	default:
		return upper0, ""
	}
}
