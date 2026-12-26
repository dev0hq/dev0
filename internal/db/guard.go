package db

import (
	"fmt"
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
}

type scannedStmt struct {
	tokens []sqlToken
}

func isDollarTagStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isDollarTagCont(b byte) bool {
	return isDollarTagStart(b) || (b >= '0' && b <= '9')
}

// matchDollarTag returns the length of a PostgreSQL dollar-quote delimiter starting at s[i] (including both '$'),
// or 0 if s[i:] does not begin with $$ or $tag$.
func matchDollarTag(s string, i int) int {
	if i >= len(s) || s[i] != '$' {
		return 0
	}
	if i+1 < len(s) && s[i+1] == '$' {
		return 2
	}
	j := i + 1
	if j >= len(s) || !isDollarTagStart(s[j]) {
		return 0
	}
	j++
	for j < len(s) && isDollarTagCont(s[j]) {
		j++
	}
	if j < len(s) && s[j] == '$' {
		return j - i + 1
	}
	return 0
}

type sqlScanMode struct {
	backslashEscape bool
	hashComment     bool
	bracketIdent    bool
}

type sqlScanFlags struct {
	sawBackslashInSingle bool
	sawHash              bool
	sawBracket           bool
}

// scanAndSplitSQL parses SQL into semicolon-delimited statements while skipping comments and quoted/dollar-quoted strings.
// It returns unclosed=true when a string literal or block comment is not properly terminated.
func scanAndSplitSQL(sqlText string) (stmts []scannedStmt, unclosed bool) {
	stmts, unclosed, _ = scanAndSplitSQLWithMode(sqlText, sqlScanMode{
		backslashEscape: true,
		hashComment:     true,
		bracketIdent:    false,
	})
	return stmts, unclosed
}

func scanAndSplitSQLWithMode(sqlText string, mode sqlScanMode) (stmts []scannedStmt, unclosed bool, flags sqlScanFlags) {
	var (
		curTokens []sqlToken
		depth     int
		prevSym   byte
	)
	flush := func() {
		if len(curTokens) > 0 {
			stmts = append(stmts, scannedStmt{tokens: curTokens})
			curTokens = nil
		}
		depth = 0
		prevSym = 0
	}

	inSingle := false
	inSingleEscape := false
	inDouble := false
	inBacktick := false
	inBracket := false
	inLineComment := false
	inBlockComment := false
	execCommentDepth := 0
	dollarTag := ""

	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		var next byte
		if i+1 < len(sqlText) {
			next = sqlText[i+1]
		}
		if inLineComment {
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			if ch == '*' && next == '/' {
				inBlockComment = false
				i++
			}
			continue
		}
		if dollarTag != "" {
			if ch == '$' && strings.HasPrefix(sqlText[i:], dollarTag) {
				i += len(dollarTag) - 1
				dollarTag = ""
				prevSym = '$'
			}
			continue
		}
		if inSingle {
			if ch == '\\' {
				flags.sawBackslashInSingle = true
			}
			if inSingleEscape && ch == '\\' && next != 0 {
				i++
				continue
			}
			if ch == '\'' {
				if next == '\'' {
					i++
				} else {
					inSingle = false
					inSingleEscape = false
					prevSym = '\''
				}
			}
			continue
		}
		if inDouble {
			if ch == '"' {
				if next == '"' {
					i++
				} else {
					inDouble = false
					prevSym = '"'
				}
			}
			continue
		}
		if inBacktick {
			if ch == '`' {
				if next == '`' {
					i++
				} else {
					inBacktick = false
					prevSym = '`'
				}
			}
			continue
		}
		if inBracket {
			if ch == ']' {
				if next == ']' {
					i++
				} else {
					inBracket = false
					prevSym = ']'
				}
			}
			continue
		}

		// Outside strings and comments.
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			continue
		}
		if execCommentDepth > 0 && ch == '*' && next == '/' {
			execCommentDepth--
			i++
			continue
		}
		if ch == '-' && next == '-' {
			inLineComment = true
			i++
			continue
		}
		if ch == '#' {
			flags.sawHash = true
			if mode.hashComment {
				inLineComment = true
				continue
			}
			prevSym = ch
			continue
		}
		if ch == '/' && next == '*' {
			// MySQL conditional/executable comments (/*! ... */ and /*!50000 ... */) execute their body.
			if i+2 < len(sqlText) && sqlText[i+2] == '!' {
				execCommentDepth++
				i += 2
				for i+1 < len(sqlText) && sqlText[i+1] >= '0' && sqlText[i+1] <= '9' {
					i++
				}
				continue
			}
			inBlockComment = true
			i++
			continue
		}
		if (ch == 'E' || ch == 'e') && next == '\'' && prevSym != 'A' {
			inSingle = true
			inSingleEscape = true
			i++
			continue
		}
		if ch == '\'' {
			inSingle = true
			inSingleEscape = mode.backslashEscape
			continue
		}
		if ch == '"' {
			inDouble = true
			continue
		}
		if ch == '`' {
			inBacktick = true
			continue
		}
		if ch == '[' {
			flags.sawBracket = true
			if mode.bracketIdent {
				inBracket = true
				continue
			}
			prevSym = ch
			continue
		}
		if ch == '$' {
			if tagLen := matchDollarTag(sqlText, i); tagLen > 0 {
				dollarTag = sqlText[i : i+tagLen]
				i += tagLen - 1
				continue
			}
		}
		if ch == ';' {
			flush()
			continue
		}
		if ch == '(' {
			depth++
			prevSym = '('
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			prevSym = ')'
			continue
		}
		if ch == '=' {
			curTokens = append(curTokens, sqlToken{upper: "=", depth: depth, prevSym: prevSym})
			prevSym = '='
			continue
		}
		if isIdentByte(ch) {
			start := i
			for i+1 < len(sqlText) && isIdentByte(sqlText[i+1]) {
				i++
			}
			curTokens = append(curTokens, sqlToken{
				upper:   strings.ToUpper(sqlText[start : i+1]),
				depth:   depth,
				prevSym: prevSym,
			})
			prevSym = 'A'
			continue
		}
		prevSym = ch
	}

	if inSingle || inDouble || inBacktick || inBracket || inBlockComment || execCommentDepth > 0 || dollarTag != "" {
		unclosed = true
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

var safeModeBlockedVerbs = map[string]bool{
	"DROP":       true,
	"TRUNCATE":   true,
	"ALTER":      true,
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
	"DO":         true,
	"REINDEX":    true,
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

func hasWhereAtDepth(tokens []sqlToken, startIdx, targetDepth int) bool {
	for i := startIdx; i < len(tokens); i++ {
		if tokens[i].depth < targetDepth {
			break
		}
		if tokens[i].depth == targetDepth && tokens[i].upper == "WHERE" {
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
		switch tok.upper {
		case "SELECT":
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

func validateStatement(tokens []sqlToken, readOnly, safeMode bool) error {
	if len(tokens) == 0 {
		return nil
	}
	first := tokens[0].upper
	baseDepth := tokens[0].depth

	if first == "PRAGMA" {
		if isWritePragma(tokens) {
			if readOnly {
				return fmt.Errorf("blocked by read-only lock: write PRAGMA is not allowed")
			}
			if safeMode {
				return fmt.Errorf("blocked by Safe Mode: write PRAGMA requires disabling Safe Mode")
			}
		}
		return nil
	}

	if first == "EXPLAIN" {
		idx := 1
		if idx < len(tokens) && tokens[idx].upper == "QUERY" && idx+1 < len(tokens) && tokens[idx+1].upper == "PLAN" {
			idx += 2
		}
		// Inspect EXPLAIN options (MySQL FORMAT=..., Postgres (ANALYZE ...), etc.) before the inner SQL verb.
		// Fail closed on ANALYZE/ANALYSE anywhere before the inner statement because it executes the query.
		for idx < len(tokens) {
			tok := tokens[idx]
			if tok.upper == "ANALYZE" || tok.upper == "ANALYSE" {
				if readOnly {
					return fmt.Errorf("blocked by read-only lock: EXPLAIN ANALYZE executes statements")
				}
				if safeMode {
					return fmt.Errorf("blocked by Safe Mode: EXPLAIN ANALYZE executes statements")
				}
				idx++
				continue
			}
			if tok.depth > baseDepth {
				idx++
				continue
			}
			if tok.upper == "FORMAT" {
				idx++
				if idx < len(tokens) && tokens[idx].depth == baseDepth && tokens[idx].upper == "=" {
					idx++
				}
				if idx < len(tokens) && tokens[idx].depth == baseDepth {
					val := tokens[idx].upper
					if val == "ANALYZE" || val == "ANALYSE" {
						if readOnly {
							return fmt.Errorf("blocked by read-only lock: EXPLAIN ANALYZE executes statements")
						}
						if safeMode {
							return fmt.Errorf("blocked by Safe Mode: EXPLAIN ANALYZE executes statements")
						}
					}
					idx++
				}
				continue
			}
			switch tok.upper {
			case "VERBOSE", "COSTS", "BUFFERS", "SETTINGS", "TIMING", "SUMMARY", "WAL",
				"MEMORY", "SERIALIZE", "GENERIC_PLAN", "EXTENDED", "PARTITIONS",
				"TRUE", "FALSE", "ON", "OFF", "=":
				idx++
				continue
			}
			break
		}
		if idx < len(tokens) {
			return validateStatement(tokens[idx:], readOnly, safeMode)
		}
		return nil
	}

	if readOnly && readOnlyBlockedVerbs[first] {
		return fmt.Errorf("blocked by read-only lock: %s requires write access", first)
	}
	if safeMode && safeModeBlockedVerbs[first] {
		return fmt.Errorf("blocked by Safe Mode: %s requires disabling Safe Mode or explicit unlock", first)
	}
	if safeMode && (first == "DELETE" || first == "UPDATE") {
		if !hasWhereAtDepth(tokens, 1, baseDepth) {
			return fmt.Errorf("blocked by Safe Mode: %s statement missing WHERE clause", first)
		}
	}

	if (readOnly || safeMode) && (first == "SELECT" || first == "WITH") && hasSelectInto(tokens) {
		if readOnly {
			return fmt.Errorf("blocked by read-only lock: SELECT ... INTO is not allowed")
		}
		return fmt.Errorf("blocked by Safe Mode: SELECT ... INTO requires disabling Safe Mode")
	}

	if first == "WITH" {
		// Inspect every CTE subquery (immediately after '(') and the top-level main statement.
		for i := 1; i < len(tokens); i++ {
			tok := tokens[i]
			atStmtPos := tok.depth == baseDepth || tok.prevSym == '('
			if !atStmtPos {
				continue
			}
			if readOnly && readOnlyBlockedVerbs[tok.upper] {
				return fmt.Errorf("blocked by read-only lock: CTE contains %s", tok.upper)
			}
			if safeMode && safeModeBlockedVerbs[tok.upper] {
				return fmt.Errorf("blocked by Safe Mode: CTE contains %s", tok.upper)
			}
			if safeMode && (tok.upper == "DELETE" || tok.upper == "UPDATE") {
				if !hasWhereAtDepth(tokens, i+1, tok.depth) {
					return fmt.Errorf("blocked by Safe Mode: CTE %s statement missing WHERE clause", tok.upper)
				}
			}
		}
	}
	return nil
}

// stripLeadingSQLComments removes leading whitespace and SQL comments (--, #, /* ... */).
func stripLeadingSQLComments(s string) string {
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
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return ""
			}
			i += 2 + end + 2
			continue
		}
		break
	}
	return s[i:]
}

func firstSQLVerb(s string) string {
	body := stripLeadingSQLComments(s)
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

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func eqFoldLimit(s string) bool {
	if len(s) != 5 {
		return false
	}
	return (s[0]|0x20) == 'l' && (s[1]|0x20) == 'i' && (s[2]|0x20) == 'm' && (s[3]|0x20) == 'i' && (s[4]|0x20) == 't'
}

// hasTopLevelLimit reports whether sql contains a LIMIT keyword outside strings, comments, and parentheses.
func hasTopLevelLimit(sql string) bool {
	stmts, _ := scanAndSplitSQL(sql)
	for _, st := range stmts {
		for _, tok := range st.tokens {
			if tok.depth == 0 && eqFoldLimit(tok.upper) {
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
	baseMode := sqlScanMode{backslashEscape: false, hashComment: false, bracketIdent: false}
	flags, err := validateQueryWithMode(trimmed, baseMode, readOnly, safeMode)
	if err != nil {
		return err
	}
	if !flags.sawBackslashInSingle && !flags.sawHash && !flags.sawBracket {
		return nil
	}
	var extraModes []sqlScanMode
	if flags.sawBackslashInSingle || flags.sawHash {
		extraModes = append(extraModes, sqlScanMode{backslashEscape: true, hashComment: true, bracketIdent: false})
		if flags.sawBackslashInSingle && flags.sawHash {
			extraModes = append(extraModes,
				sqlScanMode{backslashEscape: true, hashComment: false, bracketIdent: false},
				sqlScanMode{backslashEscape: false, hashComment: true, bracketIdent: false},
			)
		}
	}
	if flags.sawBracket {
		extraModes = append(extraModes, sqlScanMode{backslashEscape: false, hashComment: false, bracketIdent: true})
		if flags.sawBackslashInSingle {
			extraModes = append(extraModes, sqlScanMode{backslashEscape: true, hashComment: false, bracketIdent: true})
		}
		if flags.sawHash {
			extraModes = append(extraModes, sqlScanMode{backslashEscape: false, hashComment: true, bracketIdent: true})
		}
	}
	for _, m := range extraModes {
		if _, err := validateQueryWithMode(trimmed, m, readOnly, safeMode); err != nil {
			return err
		}
	}
	return nil
}

// InjectPagination wraps simple SELECT statements lacking LIMIT with a safe page bound.
func InjectPagination(sqlText string, limit, offset int) string {
	if limit <= 0 {
		limit = defaultQueryLimit
	} else if limit > maxQueryLimit {
		limit = maxQueryLimit
	}
	if offset < 0 {
		offset = 0
	}
	trimmed := strings.TrimRight(strings.TrimSpace(sqlText), ";")
	verb := firstSQLVerb(trimmed)
	switch verb {
	case "SHOW", "PRAGMA", "EXPLAIN", "DESCRIBE", "DESC", "TABLE", "VALUES":
		return sqlText
	case "SELECT", "WITH":
	default:
		return sqlText
	}
	if hasTopLevelLimit(trimmed) {
		return trimmed
	}
	if stmts, unclosed := scanAndSplitSQL(trimmed); unclosed || len(stmts) > 1 {
		return sqlText
	}
	return fmt.Sprintf("%s LIMIT %d OFFSET %d", trimmed, limit, offset)
}
