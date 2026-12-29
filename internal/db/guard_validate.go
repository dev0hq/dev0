package db

import (
	"fmt"
	"strings"
)

// stripLeadingSQLCommentsWithNesting removes leading whitespace and SQL comments (--, #, /* ... */).
// Nested block comments are only honored when nestedComments is true (PostgreSQL/MSSQL).
func stripLeadingSQLCommentsWithNesting(s string, nestedComments bool) string {
	i := 0
	for i < len(s) {
		ch := s[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if ch == '-' && i+1 < len(s) && s[i+1] == '-' {
			i += 2
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return ""
			}
			i += nl + 1
			continue
		}
		if ch == '#' {
			i++
			nl := strings.IndexByte(s[i:], '\n')
			if nl < 0 {
				return ""
			}
			i += nl + 1
			continue
		}
		if ch == '/' && i+1 < len(s) && s[i+1] == '*' {
			if i+2 < len(s) && s[i+2] == '!' {
				break
			}
			i += 2
			depth := 1
			for i < len(s) && depth > 0 {
				if nestedComments && s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if s[i] == '*' && i+1 < len(s) && s[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			if depth != 0 {
				return ""
			}
			continue
		}
		break
	}
	return s[i:]
}

func firstSQLVerb(s string) string { return firstSQLVerbWithNesting(s, false) }

func firstSQLVerbWithNesting(s string, nestedComments bool) string {
	body := stripLeadingSQLCommentsWithNesting(s, nestedComments)
	end := 0
	for end < len(body) {
		c := body[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			end++
			continue
		}
		break
	}
	return strings.ToUpper(body[:end])
}

func eqFoldLimit(s string) bool {
	if len(s) != 5 {
		return false
	}
	return (s[0]|0x20) == 'l' && (s[1]|0x20) == 'i' && (s[2]|0x20) == 'm' && (s[3]|0x20) == 'i' && (s[4]|0x20) == 't'
}

// hasTopLevelLimitWithMode reports whether sql contains an unquoted LIMIT keyword outside strings, comments, and parentheses.
func hasTopLevelLimitWithMode(sql string, mode sqlScanMode) bool {
	stmts, _, _ := scanAndSplitSQLWithMode(sql, mode)
	for _, st := range stmts {
		for _, tok := range st.tokens {
			if !tok.quoted && tok.depth == 0 && eqFoldLimit(tok.upper) {
				return true
			}
		}
	}
	return false
}

func validateQueryWithMode(trimmed string, mode sqlScanMode, readOnly, safeMode bool) (sqlScanFlags, error) {
	stmts, unclosed, flags := scanAndSplitSQLWithMode(trimmed, mode)
	if unclosed {
		return flags, fmt.Errorf("blocked: SQL contains unterminated string literal or comment")
	}
	for _, st := range stmts {
		if err := validateStatement(st.tokens, readOnly, safeMode); err != nil {
			return flags, err
		}
	}
	return flags, nil
}

// ValidateQuery fails closed on unclosed quotes/comments and validates every statement
// across dialect quoting modes (MySQL backslash/'#'//*!...*/, ANSI/Postgres/SQLite, and MSSQL [ident]),
// including CTEs, multi-statement SQL, SELECT ... INTO, PRAGMA writes, and EXPLAIN ANALYZE.
func ValidateQuery(sqlText string, readOnly, safeMode bool) error {
	trimmed := strings.TrimSpace(sqlText)
	if trimmed == "" {
		return fmt.Errorf("query is empty")
	}
	if !readOnly && !safeMode {
		return nil
	}
	baseMode := sqlScanMode{}
	flags, err := validateQueryWithMode(trimmed, baseMode, readOnly, safeMode)
	if err != nil {
		return err
	}
	if !flags.sawBackslashInSingle && !flags.sawHash && !flags.sawBracket && !flags.sawDollarQuote && !flags.sawNestedBlockComment {
		return nil
	}
	var extraModes []sqlScanMode
	if flags.sawBackslashInSingle || flags.sawHash {
		extraModes = append(extraModes, sqlScanMode{backslashEscape: true, hashComment: true})
		if flags.sawBackslashInSingle && flags.sawHash {
			extraModes = append(extraModes,
				sqlScanMode{backslashEscape: true},
				sqlScanMode{hashComment: true},
			)
		}
	}
	if flags.sawBracket {
		extraModes = append(extraModes, sqlScanMode{bracketIdent: true})
		if flags.sawBackslashInSingle {
			extraModes = append(extraModes, sqlScanMode{backslashEscape: true, bracketIdent: true})
		}
		if flags.sawHash {
			extraModes = append(extraModes, sqlScanMode{hashComment: true, bracketIdent: true})
		}
	}
	if flags.sawDollarQuote {
		extraModes = append(extraModes, sqlScanMode{dollarQuote: true})
		if flags.sawBackslashInSingle || flags.sawHash {
			extraModes = append(extraModes, sqlScanMode{backslashEscape: true, hashComment: true, dollarQuote: true})
		}
		if flags.sawBracket {
			extraModes = append(extraModes, sqlScanMode{bracketIdent: true, dollarQuote: true})
		}
	}
	if flags.sawNestedBlockComment {
		extraModes = append(extraModes, sqlScanMode{nestedComments: true})
	}
	checked := map[sqlScanMode]bool{baseMode: true}
	for i := 0; i < len(extraModes); i++ {
		m := extraModes[i]
		if checked[m] {
			continue
		}
		checked[m] = true
		mf, err := validateQueryWithMode(trimmed, m, readOnly, safeMode)
		if err != nil {
			return err
		}
		if (flags.sawNestedBlockComment || mf.sawNestedBlockComment) && !m.nestedComments {
			m.nestedComments = true
			extraModes = append(extraModes, m)
		}
	}
	return nil
}

// hasTopLevelMSSQLBound reports whether sql already contains unquoted TOP, OFFSET, or FETCH at top level.
func hasTopLevelMSSQLBound(sql string) bool {
	stmts, _, _ := scanAndSplitSQLWithMode(sql, sqlScanModeForDialect(DialectMSSQL))
	for _, st := range stmts {
		for _, tok := range st.tokens {
			if !tok.quoted && tok.depth == 0 && (tok.upper == "TOP" || tok.upper == "OFFSET" || tok.upper == "FETCH") {
				return true
			}
		}
	}
	return false
}

// hasTopLevelOrderBy reports whether sql contains an unquoted ORDER BY clause at parenthesis depth 0.
func hasTopLevelOrderBy(sql string, mode sqlScanMode) bool {
	stmts, _, _ := scanAndSplitSQLWithMode(sql, mode)
	for _, st := range stmts {
		for i := 0; i+1 < len(st.tokens); i++ {
			if !st.tokens[i].quoted && !st.tokens[i+1].quoted &&
				st.tokens[i].depth == 0 && st.tokens[i].upper == "ORDER" && st.tokens[i+1].upper == "BY" {
				return true
			}
		}
	}
	return false
}

// InjectPagination wraps simple SELECT statements lacking LIMIT with a safe page bound.
func InjectPagination(sqlText string, limit, offset int) string {
	return InjectPaginationForEngine("", sqlText, limit, offset)
}

// InjectPaginationForEngine applies dialect-aware pagination:
// T-SQL OFFSET/FETCH for MSSQL, LIMIT/OFFSET for SQLite, MySQL, MariaDB, and PostgreSQL.
func InjectPaginationForEngine(engine, sqlText string, limit, offset int) string {
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	if offset < 0 {
		offset = 0
	}
	trimmed := strings.TrimRight(strings.TrimSpace(sqlText), ";")
	dialect := NormalizeSQLDialect(engine)
	mode := sqlScanModeForDialect(dialect)
	verb := firstSQLVerbWithNesting(trimmed, mode.nestedComments)
	switch verb {
	case "SHOW", "PRAGMA", "EXPLAIN", "DESCRIBE", "DESC", "TABLE", "VALUES":
		return sqlText
	case "SELECT", "WITH":
	default:
		return sqlText
	}
	if dialect == DialectMSSQL {
		if hasTopLevelMSSQLBound(trimmed) {
			return trimmed
		}
		if stmts, unclosed, _ := scanAndSplitSQLWithMode(trimmed, mode); unclosed || len(stmts) > 1 {
			return sqlText
		}
		if !hasTopLevelOrderBy(trimmed, mode) {
			return fmt.Sprintf("%s ORDER BY (SELECT NULL) OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
		}
		return fmt.Sprintf("%s OFFSET %d ROWS FETCH NEXT %d ROWS ONLY", trimmed, offset, limit)
	}
	if hasTopLevelLimitWithMode(trimmed, mode) {
		return trimmed
	}
	if stmts, unclosed, _ := scanAndSplitSQLWithMode(trimmed, mode); unclosed || len(stmts) > 1 {
		return sqlText
	}
	return fmt.Sprintf("%s LIMIT %d OFFSET %d", trimmed, limit, offset)
}
