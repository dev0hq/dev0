package db

import (
	"fmt"
	"strings"
)

// SQLStmtKind classifies the syntactic head of a parsed SQL statement.
type SQLStmtKind string

const (
	StmtEmpty    SQLStmtKind = "empty"
	StmtSelect   SQLStmtKind = "select"
	StmtWith     SQLStmtKind = "with"
	StmtValues   SQLStmtKind = "values"
	StmtTable    SQLStmtKind = "table"
	StmtInsert   SQLStmtKind = "insert"
	StmtReplace  SQLStmtKind = "replace"
	StmtUpdate   SQLStmtKind = "update"
	StmtDelete   SQLStmtKind = "delete"
	StmtMerge    SQLStmtKind = "merge"
	StmtDDL      SQLStmtKind = "ddl"
	StmtDCL      SQLStmtKind = "dcl"
	StmtTCL      SQLStmtKind = "tcl"
	StmtPragma   SQLStmtKind = "pragma"
	StmtExplain  SQLStmtKind = "explain"
	StmtShow     SQLStmtKind = "show"
	StmtDescribe SQLStmtKind = "describe"
	StmtExec     SQLStmtKind = "exec"
	StmtAdmin    SQLStmtKind = "admin"
	StmtUnknown  SQLStmtKind = "unknown"
)

// SQLWriteClass classifies the side-effect risk of a SQL statement for policy and MCP approval.
type SQLWriteClass string

const (
	WriteClassRead        SQLWriteClass = "read"
	WriteClassDMLScoped   SQLWriteClass = "dml_scoped"
	WriteClassDMLUnscoped SQLWriteClass = "dml_unscoped"
	WriteClassDDL         SQLWriteClass = "ddl"
	WriteClassExec        SQLWriteClass = "exec"
	WriteClassAdmin       SQLWriteClass = "admin"
	WriteClassTransaction SQLWriteClass = "transaction"
	WriteClassUnknown     SQLWriteClass = "unknown"
)

// ASTCTE captures a parsed Common Table Expression body inside a WITH statement.
type ASTCTE struct {
	Verb          string        `json:"verb"`
	Kind          SQLStmtKind   `json:"kind"`
	WriteClass    SQLWriteClass `json:"writeClass"`
	HasWhere      bool          `json:"hasWhere,omitempty"`
	HasSelectInto bool          `json:"hasSelectInto,omitempty"`
	Stmt          *ASTStatement `json:"stmt,omitempty"`
}

// ASTStatement is a lightweight dialect-parameterized AST node produced atop LexSQL.
type ASTStatement struct {
	Dialect          SQLDialect    `json:"dialect"`
	Verb             string        `json:"verb"`
	VerbQuoted       bool          `json:"verbQuoted,omitempty"`
	Kind             SQLStmtKind   `json:"kind"`
	WriteClass       SQLWriteClass `json:"writeClass"`
	HasWhere         bool          `json:"hasWhere,omitempty"`
	HasSelectInto    bool          `json:"hasSelectInto,omitempty"`
	HasLimit         bool          `json:"hasLimit,omitempty"`
	HasTop           bool          `json:"hasTop,omitempty"`
	HasOffset        bool          `json:"hasOffset,omitempty"`
	HasFetch         bool          `json:"hasFetch,omitempty"`
	HasOrderBy       bool          `json:"hasOrderBy,omitempty"`
	HasReturning     bool          `json:"hasReturning,omitempty"`
	IsExplainAnalyze bool          `json:"isExplainAnalyze,omitempty"`
	IsWritePragma    bool          `json:"isWritePragma,omitempty"`
	HasProcCall      bool          `json:"hasProcCall,omitempty"`
	ReferencedProcs  []string      `json:"referencedProcs,omitempty"`
	CTEs             []ASTCTE      `json:"ctes,omitempty"`
	Inner            *ASTStatement `json:"inner,omitempty"`
	Unclosed         bool          `json:"unclosed,omitempty"`
	tokens           []sqlToken
}

// SQLPolicyDecision unifies Safe Mode, Read-Only, pagination eligibility, and MCP approval decisions.
type SQLPolicyDecision struct {
	Dialect             SQLDialect     `json:"dialect"`
	ReadOnly            bool           `json:"readOnly"`
	SafeMode            bool           `json:"safeMode"`
	Allowed             bool           `json:"allowed"`
	Reason              string         `json:"reason,omitempty"`
	RequiresMCPApproval bool           `json:"requiresMcpApproval"`
	PaginationEligible  bool           `json:"paginationEligible"`
	PaginationStyle     string         `json:"paginationStyle,omitempty"` // limit_offset | offset_fetch | none
	WriteClass          SQLWriteClass  `json:"writeClass"`
	Statements          []ASTStatement `json:"statements,omitempty"`
}

func writeClassSeverity(c SQLWriteClass) int {
	switch c {
	case WriteClassRead:
		return 0
	case WriteClassTransaction:
		return 1
	case WriteClassDMLScoped:
		return 2
	case WriteClassDMLUnscoped:
		return 3
	case WriteClassDDL:
		return 4
	case WriteClassAdmin:
		return 5
	case WriteClassExec:
		return 6
	default:
		return 7
	}
}

func maxWriteClass(a, b SQLWriteClass) SQLWriteClass {
	if writeClassSeverity(b) > writeClassSeverity(a) {
		return b
	}
	return a
}

func isStoredProcName(upper string) bool {
	return strings.HasPrefix(upper, "SP_") || strings.HasPrefix(upper, "XP_")
}

func classifyStmtKind(verb string) SQLStmtKind {
	switch verb {
	case "":
		return StmtEmpty
	case "SELECT":
		return StmtSelect
	case "WITH":
		return StmtWith
	case "VALUES":
		return StmtValues
	case "TABLE":
		return StmtTable
	case "INSERT":
		return StmtInsert
	case "REPLACE":
		return StmtReplace
	case "UPDATE":
		return StmtUpdate
	case "DELETE":
		return StmtDelete
	case "MERGE":
		return StmtMerge
	case "CREATE", "ALTER", "DROP", "TRUNCATE", "RENAME", "COMMENT", "REFRESH", "CLUSTER", "REINDEX":
		return StmtDDL
	case "GRANT", "REVOKE", "DENY", "SECURITY", "REASSIGN":
		return StmtDCL
	case "BEGIN", "START", "COMMIT", "ROLLBACK", "SAVEPOINT", "RELEASE", "SET", "LOCK", "UNLOCK":
		return StmtTCL
	case "PRAGMA":
		return StmtPragma
	case "EXPLAIN":
		return StmtExplain
	case "SHOW":
		return StmtShow
	case "DESCRIBE", "DESC":
		return StmtDescribe
	case "EXEC", "EXECUTE", "CALL", "DO":
		return StmtExec
	case "COPY", "LOAD", "VACUUM", "ATTACH", "DETACH", "ANALYZE", "IMPORT",
		"SHUTDOWN", "KILL", "FLUSH", "RESET", "PURGE", "BACKUP", "RESTORE",
		"DBCC", "BULK", "OPTIMIZE", "REPAIR", "CHECKPOINT", "DISCARD",
		"PREPARE", "DEALLOCATE", "BINLOG", "RESTART", "CLONE", "INSTALL",
		"UNINSTALL", "RECONFIGURE", "WRITETEXT", "UPDATETEXT", "ENABLE",
		"DISABLE", "RECEIVE":
		return StmtAdmin
	default:
		if isStoredProcName(verb) {
			return StmtExec
		}
		return StmtUnknown
	}
}

func baseWriteClass(st ASTStatement) SQLWriteClass {
	if st.VerbQuoted {
		return WriteClassUnknown
	}
	switch st.Kind {
	case StmtEmpty:
		return WriteClassRead
	case StmtSelect, StmtValues, StmtTable, StmtShow, StmtDescribe:
		if st.HasSelectInto {
			return WriteClassDDL
		}
		return WriteClassRead
	case StmtWith:
		cls := WriteClassRead
		if st.HasSelectInto {
			cls = WriteClassDDL
		}
		for _, cte := range st.CTEs {
			cls = maxWriteClass(cls, cte.WriteClass)
		}
		return cls
	case StmtPragma:
		if st.IsWritePragma {
			return WriteClassAdmin
		}
		return WriteClassRead
	case StmtExplain:
		if st.IsExplainAnalyze {
			return WriteClassExec
		}
		if st.Inner != nil {
			return st.Inner.WriteClass
		}
		return WriteClassRead
	case StmtInsert, StmtReplace, StmtMerge:
		return WriteClassDMLScoped
	case StmtUpdate, StmtDelete:
		if st.HasWhere {
			return WriteClassDMLScoped
		}
		return WriteClassDMLUnscoped
	case StmtDDL, StmtDCL:
		return WriteClassDDL
	case StmtTCL:
		return WriteClassTransaction
	case StmtExec:
		return WriteClassExec
	case StmtAdmin:
		return WriteClassAdmin
	default:
		return WriteClassUnknown
	}
}

type sqlASTParser struct {
	dialect SQLDialect
}

func (p *sqlASTParser) parseStatement(tokens []sqlToken) ASTStatement {
	if len(tokens) == 0 {
		return ASTStatement{Dialect: p.dialect, Kind: StmtEmpty, WriteClass: WriteClassRead}
	}
	first := tokens[0]
	baseDepth := first.depth
	st := ASTStatement{
		Dialect:    p.dialect,
		Verb:       first.upper,
		VerbQuoted: first.quoted,
		Kind:       classifyStmtKind(first.upper),
		tokens:     tokens,
	}

	// Detect schema-qualified or bare stored procedure references (e.g. dbo.sp_executesql, xp_cmdshell).
	if isStoredProcName(first.upper) || first.upper == "EXEC" || first.upper == "EXECUTE" {
		st.HasProcCall = true
		st.ReferencedProcs = append(st.ReferencedProcs, first.upper)
	}
	for i := 1; i < len(tokens) && tokens[i].prevSym == '.'; i++ {
		if isSafeModeBlockedVerb(tokens[i].upper) {
			st.HasProcCall = true
			st.ReferencedProcs = append(st.ReferencedProcs, tokens[i].upper)
		}
	}

	// Scan top-level clauses once for pagination, WHERE, RETURNING, and SELECT INTO.
	for i, tok := range tokens {
		if tok.quoted {
			continue
		}
		if tok.depth == baseDepth {
			switch tok.upper {
			case "WHERE":
				if i > 0 {
					st.HasWhere = true
				}
			case "LIMIT":
				st.HasLimit = true
			case "TOP":
				st.HasTop = true
			case "OFFSET":
				st.HasOffset = true
			case "FETCH":
				st.HasFetch = true
			case "RETURNING":
				st.HasReturning = true
			case "ORDER":
				if i+1 < len(tokens) && !tokens[i+1].quoted && tokens[i+1].depth == baseDepth && tokens[i+1].upper == "BY" {
					st.HasOrderBy = true
				}
			}
		}
	}

	switch st.Kind {
	case StmtPragma:
		st.IsWritePragma = isWritePragma(tokens)
	case StmtExplain:
		p.parseExplainTail(&st, tokens, baseDepth)
	case StmtSelect, StmtTable, StmtValues:
		st.HasSelectInto = hasSelectInto(tokens)
	case StmtWith:
		st.HasSelectInto = hasSelectInto(tokens)
		p.parseWithCTEs(&st, tokens, baseDepth)
	}

	st.WriteClass = baseWriteClass(st)
	if st.HasProcCall {
		if st.WriteClass == WriteClassUnknown || writeClassSeverity(WriteClassExec) > writeClassSeverity(st.WriteClass) {
			st.WriteClass = WriteClassExec
		}
	}
	return st
}

// parseExplainTail parses EXPLAIN [QUERY PLAN] [(options)] [FORMAT[=]val] <inner-stmt>.
// Any ANALYZE/ANALYSE option before the inner statement marks IsExplainAnalyze = true.
func (p *sqlASTParser) parseExplainTail(st *ASTStatement, tokens []sqlToken, baseDepth int) {
	idx := 1
	if idx < len(tokens) && tokens[idx].upper == "QUERY" && idx+1 < len(tokens) && tokens[idx+1].upper == "PLAN" {
		idx += 2
	}
	for idx < len(tokens) {
		tok := tokens[idx]
		if tok.upper == "ANALYZE" || tok.upper == "ANALYSE" {
			st.IsExplainAnalyze = true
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
					st.IsExplainAnalyze = true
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
		inner := p.parseStatement(tokens[idx:])
		st.Inner = &inner
	}
}

// parseWithCTEs recursively parses each CTE subquery and top-level main statement inside WITH.
func (p *sqlASTParser) parseWithCTEs(st *ASTStatement, tokens []sqlToken, baseDepth int) {
	for i := 1; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.quoted {
			continue
		}
		atStmtPos := tok.depth == baseDepth || tok.prevSym == '('
		if !atStmtPos {
			continue
		}
		kind := classifyStmtKind(tok.upper)
		if !readOnlyBlockedVerbs[tok.upper] && !isSafeModeBlockedVerb(tok.upper) && kind != StmtSelect && kind != StmtValues && kind != StmtTable {
			continue
		}
		subEnd := i + 1
		for subEnd < len(tokens) && tokens[subEnd].depth >= tok.depth {
			subEnd++
		}
		subTokens := tokens[i:subEnd]
		hasWhere := hasWhereAtDepth(subTokens, 1, tok.depth)
		cls := WriteClassRead
		switch {
		case isSafeModeBlockedVerb(tok.upper):
			switch kind {
			case StmtExec:
				cls = WriteClassExec
			case StmtAdmin:
				cls = WriteClassAdmin
			default:
				cls = WriteClassDDL
			}
		case tok.upper == "DELETE" || tok.upper == "UPDATE":
			if hasWhere {
				cls = WriteClassDMLScoped
			} else {
				cls = WriteClassDMLUnscoped
			}
		case readOnlyBlockedVerbs[tok.upper]:
			if kind == StmtTCL {
				cls = WriteClassTransaction
			} else {
				cls = WriteClassDMLScoped
			}
		}
		st.CTEs = append(st.CTEs, ASTCTE{
			Verb:       tok.upper,
			Kind:       kind,
			WriteClass: cls,
			HasWhere:   hasWhere,
		})
	}
}

// parseASTStatementsWithMode parses SQL text into dialect-parameterized ASTStatement nodes.
func parseASTStatementsWithMode(sqlText string, mode sqlScanMode, dialect SQLDialect) ([]ASTStatement, bool, sqlScanFlags) {
	stmts, unclosed, flags := scanAndSplitSQLWithMode(sqlText, mode)
	parser := &sqlASTParser{dialect: dialect}
	out := make([]ASTStatement, 0, len(stmts))
	for _, s := range stmts {
		st := parser.parseStatement(s.tokens)
		st.Unclosed = unclosed
		out = append(out, st)
	}
	return out, unclosed, flags
}

// ParseSQLStatements tokenizes and parses sqlText into ASTStatement nodes for the given engine dialect.
func ParseSQLStatements(engine, sqlText string) ([]ASTStatement, bool, sqlScanFlags) {
	dialect := NormalizeSQLDialect(engine)
	mode := sqlScanModeForDialect(dialect)
	return parseASTStatementsWithMode(sqlText, mode, dialect)
}

func evaluateASTStatement(st ASTStatement, readOnly, safeMode bool) error {
	if len(st.tokens) == 0 || st.Kind == StmtEmpty {
		return nil
	}
	first := st.Verb
	if st.VerbQuoted {
		if readOnly {
			return fmt.Errorf("blocked by read-only lock: quoted statement verb is not allowed")
		}
		if safeMode {
			return fmt.Errorf("blocked by Safe Mode: quoted statement verb requires disabling Safe Mode")
		}
	}
	if st.Kind == StmtPragma {
		if st.IsWritePragma {
			if readOnly {
				return fmt.Errorf("blocked by read-only lock: write PRAGMA is not allowed")
			}
			if safeMode {
				return fmt.Errorf("blocked by Safe Mode: write PRAGMA requires disabling Safe Mode")
			}
		}
		return nil
	}
	if st.Kind == StmtExplain {
		if st.IsExplainAnalyze {
			if readOnly {
				return fmt.Errorf("blocked by read-only lock: EXPLAIN ANALYZE executes statements")
			}
			if safeMode {
				return fmt.Errorf("blocked by Safe Mode: EXPLAIN ANALYZE executes statements")
			}
		}
		if st.Inner != nil {
			return evaluateASTStatement(*st.Inner, readOnly, safeMode)
		}
		return nil
	}
	if readOnly {
		if readOnlyBlockedVerbs[first] {
			return fmt.Errorf("blocked by read-only lock: %s requires write access", first)
		}
		if !readOnlyAllowedVerbs[first] {
			return fmt.Errorf("blocked by read-only lock: %s is not an allowed read-only statement", first)
		}
	}
	if safeMode && isSafeModeBlockedVerb(first) {
		return fmt.Errorf("blocked by Safe Mode: %s requires disabling Safe Mode or explicit unlock", first)
	}
	if safeMode && st.HasProcCall {
		proc := first
		if len(st.ReferencedProcs) > 0 {
			proc = st.ReferencedProcs[0]
		}
		return fmt.Errorf("blocked by Safe Mode: %s requires disabling Safe Mode or explicit unlock", proc)
	}
	if safeMode && (first == "DELETE" || first == "UPDATE") && !st.HasWhere {
		return fmt.Errorf("blocked by Safe Mode: %s statement missing WHERE clause", first)
	}
	if (readOnly || safeMode) && (first == "SELECT" || first == "WITH" || first == "TABLE" || first == "VALUES") && st.HasSelectInto {
		if readOnly {
			return fmt.Errorf("blocked by read-only lock: %s ... INTO is not allowed", first)
		}
		return fmt.Errorf("blocked by Safe Mode: %s ... INTO requires disabling Safe Mode", first)
	}
	if st.Kind == StmtWith {
		for _, cte := range st.CTEs {
			if readOnly && readOnlyBlockedVerbs[cte.Verb] {
				return fmt.Errorf("blocked by read-only lock: CTE contains %s", cte.Verb)
			}
			if safeMode && isSafeModeBlockedVerb(cte.Verb) {
				return fmt.Errorf("blocked by Safe Mode: CTE contains %s", cte.Verb)
			}
			if safeMode && (cte.Verb == "DELETE" || cte.Verb == "UPDATE") && !cte.HasWhere {
				return fmt.Errorf("blocked by Safe Mode: CTE %s statement missing WHERE clause", cte.Verb)
			}
		}
	}
	return nil
}

func evaluatePaginationEligibility(dialect SQLDialect, stmts []ASTStatement, unclosed bool) (eligible bool, style string) {
	if unclosed || len(stmts) != 1 {
		return false, "none"
	}
	st := stmts[0]
	if st.VerbQuoted {
		return false, "none"
	}
	switch st.Kind {
	case StmtSelect, StmtWith:
		if st.HasSelectInto || st.WriteClass != WriteClassRead {
			return false, "none"
		}
	default:
		return false, "none"
	}
	if dialect == DialectMSSQL {
		if st.HasTop || st.HasOffset || st.HasFetch {
			return false, "offset_fetch"
		}
		return true, "offset_fetch"
	}
	if st.HasLimit {
		return false, "limit_offset"
	}
	return true, "limit_offset"
}

// EvaluateSQLPolicy produces a unified AST-based policy decision for Safe Mode, Read-Only,
// pagination eligibility, and MCP write-approval classification for the target engine dialect.
func EvaluateSQLPolicy(engine, sqlText string, readOnly, safeMode bool) SQLPolicyDecision {
	dialect := NormalizeSQLDialect(engine)
	trimmed := strings.TrimSpace(sqlText)
	decision := SQLPolicyDecision{
		Dialect:         dialect,
		ReadOnly:        readOnly,
		SafeMode:        safeMode,
		WriteClass:      WriteClassRead,
		PaginationStyle: "none",
	}
	if trimmed == "" {
		decision.Allowed = false
		decision.Reason = "query is empty"
		decision.WriteClass = WriteClassUnknown
		decision.RequiresMCPApproval = true
		return decision
	}

	stmts, unclosed, _ := ParseSQLStatements(engine, trimmed)
	decision.Statements = stmts
	if unclosed {
		decision.Allowed = false
		decision.Reason = "blocked: SQL contains unterminated string literal or comment"
		decision.WriteClass = WriteClassUnknown
		decision.RequiresMCPApproval = true
		return decision
	}

	for _, st := range stmts {
		decision.WriteClass = maxWriteClass(decision.WriteClass, st.WriteClass)
	}
	decision.RequiresMCPApproval = decision.WriteClass != WriteClassRead
	decision.PaginationEligible, decision.PaginationStyle = evaluatePaginationEligibility(dialect, stmts, unclosed)

	if readOnly || safeMode {
		for _, st := range stmts {
			if err := evaluateASTStatement(st, readOnly, safeMode); err != nil {
				decision.Allowed = false
				decision.Reason = err.Error()
				return decision
			}
		}
	}
	decision.Allowed = true
	return decision
}

// ValidateQueryForEngine validates sqlText using the AST policy engine for a specific SQL dialect.
func ValidateQueryForEngine(engine, sqlText string, readOnly, safeMode bool) error {
	dec := EvaluateSQLPolicy(engine, sqlText, readOnly, safeMode)
	if !dec.Allowed {
		return fmt.Errorf("%s", dec.Reason)
	}
	return nil
}

// ClassifySQLForMCP classifies sqlText for MCP write-approval workflows across all 4 dialects.
func ClassifySQLForMCP(engine, sqlText string) (SQLWriteClass, bool, string) {
	dec := EvaluateSQLPolicy(engine, sqlText, true, true)
	if dec.WriteClass == WriteClassRead && dec.Allowed {
		return WriteClassRead, false, ""
	}
	reason := dec.Reason
	if reason == "" {
		reason = fmt.Sprintf("statement requires MCP write approval (%s)", dec.WriteClass)
	}
	return dec.WriteClass, true, reason
}
