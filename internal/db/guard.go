package db

import (
	"strings"
)

const (
	defaultQueryLimit = 200
	maxQueryLimit     = 5000
)

type sqlToken struct {
	upper   string
	depth   int
	prevSym byte // previous non-whitespace symbol byte (e.g. '(', ',', ';')
	quoted  bool
}

type scannedStmt struct {
	tokens []sqlToken
}

func unquoteSQLIdentUpper(raw string) string {
	if len(raw) < 2 {
		return strings.ToUpper(raw)
	}
	first, last := raw[0], raw[len(raw)-1]
	switch {
	case first == '"' && last == '"':
		return strings.ToUpper(strings.ReplaceAll(raw[1:len(raw)-1], `""`, `"`))
	case first == '`' && last == '`':
		return strings.ToUpper(strings.ReplaceAll(raw[1:len(raw)-1], "``", "`"))
	case first == '[' && last == ']':
		return strings.ToUpper(strings.ReplaceAll(raw[1:len(raw)-1], "]]", "]"))
	default:
		return strings.ToUpper(raw)
	}
}

// scanAndSplitSQL parses SQL into semicolon-delimited statements while skipping comments and quoted/dollar-quoted strings.
// It returns unclosed=true when a string literal or block comment is not properly terminated.
func scanAndSplitSQL(sqlText string) (stmts []scannedStmt, unclosed bool) {
	stmts, unclosed, _ = scanAndSplitSQLWithMode(sqlText, sqlScanMode{
		backslashEscape: true,
		hashComment:     true,
		bracketIdent:    false,
		dollarQuote:     true,
		execComment:     true,
	})
	return stmts, unclosed
}

func scanAndSplitSQLWithMode(sqlText string, mode sqlScanMode) (stmts []scannedStmt, unclosed bool, flags sqlScanFlags) {
	mode.execComment = true
	lexTokens, uncl, lexFlags := LexSQL(sqlText, mode)
	flags = lexFlags
	unclosed = uncl

	var curTokens []sqlToken
	flush := func() {
		if len(curTokens) > 0 {
			stmts = append(stmts, scannedStmt{tokens: curTokens})
			curTokens = nil
		}
	}

	for _, tok := range lexTokens {
		switch tok.Kind {
		case SQLTokSemicolon:
			flush()
		case SQLTokWord:
			curTokens = append(curTokens, sqlToken{
				upper:   tok.Upper,
				depth:   tok.Depth,
				prevSym: tok.PrevSym,
			})
		case SQLTokIdentQuoted:
			curTokens = append(curTokens, sqlToken{
				upper:   unquoteSQLIdentUpper(tok.Raw),
				depth:   tok.Depth,
				prevSym: tok.PrevSym,
				quoted:  true,
			})
		case SQLTokSymbol:
			if tok.Raw == "=" {
				curTokens = append(curTokens, sqlToken{
					upper:   "=",
					depth:   tok.Depth,
					prevSym: tok.PrevSym,
				})
			}
		}
	}
	flush()
	return stmts, unclosed, flags
}

var readOnlyBlockedVerbs = map[string]bool{
	"INSERT":     true,
	"UPDATE":     true,
	"DELETE":     true,
	"REPLACE":    true,
	"DROP":       true,
	"TRUNCATE":   true,
	"ALTER":      true,
	"CREATE":     true,
	"MERGE":      true,
	"GRANT":      true,
	"REVOKE":     true,
	"CALL":       true,
	"EXEC":       true,
	"EXECUTE":    true,
	"COPY":       true,
	"LOAD":       true,
	"VACUUM":     true,
	"ATTACH":     true,
	"DETACH":     true,
	"SET":        true,
	"BEGIN":      true,
	"START":      true,
	"COMMIT":     true,
	"ROLLBACK":   true,
	"DO":         true,
	"SAVEPOINT":  true,
	"RELEASE":    true,
	"LOCK":       true,
	"UNLOCK":     true,
	"REINDEX":    true,
	"ANALYZE":    true,
	"CLUSTER":    true,
	"COMMENT":    true,
	"RENAME":     true,
	"IMPORT":     true,
	"REFRESH":    true,
	"SHUTDOWN":   true,
	"KILL":       true,
	"FLUSH":      true,
	"RESET":      true,
	"PURGE":      true,
	"BACKUP":     true,
	"RESTORE":    true,
	"DBCC":       true,
	"BULK":       true,
	"OPTIMIZE":   true,
	"REPAIR":     true,
	"CHECKPOINT": true,
	"DISCARD":    true,
	"PREPARE":    true,
	"DEALLOCATE": true,
}

var readOnlyAllowedVerbs = map[string]bool{
	"SELECT":   true,
	"WITH":     true,
	"SHOW":     true,
	"DESCRIBE": true,
	"DESC":     true,
	"EXPLAIN":  true,
	"VALUES":   true,
	"TABLE":    true,
	"PRAGMA":   true,
}

var safeModeBlockedVerbs = map[string]bool{
	"DROP":        true,
	"TRUNCATE":    true,
	"ALTER":       true,
	"GRANT":       true,
	"REVOKE":      true,
	"CALL":        true,
	"EXEC":        true,
	"EXECUTE":     true,
	"COPY":        true,
	"LOAD":        true,
	"VACUUM":      true,
	"ATTACH":      true,
	"DETACH":      true,
	"DO":          true,
	"REINDEX":     true,
	"SHUTDOWN":    true,
	"KILL":        true,
	"FLUSH":       true,
	"RESET":       true,
	"PURGE":       true,
	"BACKUP":      true,
	"RESTORE":     true,
	"DBCC":        true,
	"BULK":        true,
	"OPTIMIZE":    true,
	"REPAIR":      true,
	"CHECKPOINT":  true,
	"DISCARD":     true,
	"PREPARE":     true,
	"DEALLOCATE":  true,
	"BINLOG":      true,
	"RESTART":     true,
	"CLONE":       true,
	"INSTALL":     true,
	"UNINSTALL":   true,
	"DENY":        true,
	"RECONFIGURE": true,
	"WRITETEXT":   true,
	"UPDATETEXT":  true,
	"ENABLE":      true,
	"DISABLE":     true,
	"RECEIVE":     true,
	"SECURITY":    true,
	"REASSIGN":    true,
}

var actionWritePragmas = map[string]bool{
	"WAL_CHECKPOINT":     true,
	"OPTIMIZE":           true,
	"INCREMENTAL_VACUUM": true,
	"SHRINK_MEMORY":      true,
}

var knownWritePragmas = map[string]bool{
	"WRITABLE_SCHEMA":           true,
	"JOURNAL_MODE":              true,
	"SYNCHRONOUS":               true,
	"FOREIGN_KEYS":              true,
	"AUTO_VACUUM":               true,
	"SECURE_DELETE":             true,
	"TRUSTED_SCHEMA":            true,
	"USER_VERSION":              true,
	"SCHEMA_VERSION":            true,
	"APPLICATION_ID":            true,
	"LOCKING_MODE":              true,
	"TEMP_STORE":                true,
	"CACHE_SIZE":                true,
	"MMAP_SIZE":                 true,
	"PAGE_SIZE":                 true,
	"ENCODING":                  true,
	"BUSY_TIMEOUT":              true,
	"DEFER_FOREIGN_KEYS":        true,
	"IGNORE_CHECK_CONSTRAINTS":  true,
	"LEGACY_ALTER_TABLE":        true,
	"RECURSIVE_TRIGGERS":        true,
	"WAL_AUTOCHECKPOINT":        true,
	"READ_UNCOMMITTED":          true,
	"HARD_HEAP_LIMIT":           true,
	"SOFT_HEAP_LIMIT":           true,
	"CHECKPOINT_FULLFSYNC":      true,
	"FULLFSYNC":                 true,
	"CASE_SENSITIVE_LIKE":       true,
	"REVERSE_UNORDERED_SELECTS": true,
	"ANALYSIS_LIMIT":            true,
	"CELL_SIZE_CHECK":           true,
	"THREADS":                   true,
	"VDBE_TRACE":                true,
	"VDBE_DEBUG":                true,
	"VDBE_LISTING":              true,
	"VDBE_ADDOPTRACE":           true,
	"QUERY_ONLY":                true,
}

func isWritePragma(tokens []sqlToken) bool {
	if len(tokens) < 2 {
		return false
	}
	for _, t := range tokens[1:] {
		if t.upper == "=" {
			return true
		}
	}
	pragmaName := tokens[1].upper
	hasArg := len(tokens) > 2 && tokens[2].depth > tokens[1].depth
	// Handle schema-qualified pragma like PRAGMA main.writable_schema(ON).
	if len(tokens) >= 3 && tokens[1].depth == tokens[2].depth && tokens[2].prevSym == '.' {
		pragmaName = tokens[2].upper
		hasArg = len(tokens) > 3 && tokens[3].depth > tokens[2].depth
	}
	if actionWritePragmas[pragmaName] {
		return true
	}
	if knownWritePragmas[pragmaName] && hasArg {
		return true
	}
	return false
}

func isSafeModeBlockedVerb(upper string) bool {
	return safeModeBlockedVerbs[upper] || strings.HasPrefix(upper, "SP_") || strings.HasPrefix(upper, "XP_") || upper == "EXEC" || upper == "EXECUTE"
}

func hasWhereAtDepth(tokens []sqlToken, startIdx, targetDepth int) bool {
	for i := startIdx; i < len(tokens); i++ {
		if tokens[i].depth < targetDepth {
			break
		}
		if !tokens[i].quoted && tokens[i].depth == targetDepth && tokens[i].upper == "WHERE" {
			return true
		}
	}
	return false
}

func hasSelectInto(tokens []sqlToken) bool {
	if len(tokens) == 0 {
		return false
	}
	inSelect := make(map[int]bool)
	for _, tok := range tokens {
		if tok.quoted {
			continue
		}
		switch tok.upper {
		case "SELECT", "TABLE", "VALUES":
			inSelect[tok.depth] = true
		case "INSERT", "REPLACE", "MERGE", "DELETE", "UPDATE", "CREATE", "ALTER", "DROP":
			if tok.prevSym == '(' || tok.depth == tokens[0].depth {
				inSelect[tok.depth] = false
			}
		case "INTO":
			if inSelect[tok.depth] {
				return true
			}
		}
	}
	return false
}
