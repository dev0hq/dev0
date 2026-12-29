package db

import (
	"fmt"
	"strings"
)

// SQLDialect identifies a supported SQL engine dialect for tokenization and splitting.
type SQLDialect string

const (
	DialectSQLite   SQLDialect = "sqlite"
	DialectMySQL    SQLDialect = "mysql"
	DialectMariaDB  SQLDialect = "mariadb"
	DialectPostgres SQLDialect = "postgres"
	DialectMSSQL    SQLDialect = "mssql"
)

// NormalizeSQLDialect maps an engine name to a canonical SQLDialect (defaulting to SQLite/ANSI rules).
func NormalizeSQLDialect(engine string) SQLDialect {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "mysql":
		return DialectMySQL
	case "mariadb":
		return DialectMariaDB
	case "postgres", "postgresql", "pg":
		return DialectPostgres
	case "mssql", "sqlserver":
		return DialectMSSQL
	default:
		return DialectSQLite
	}
}

// sqlScanMode configures dialect-specific quoting and comment behavior for the shared SQL lexer.
type sqlScanMode struct {
	backslashEscape bool // single-quoted strings interpret \' and \\ (MySQL/MariaDB; Postgres E'...')
	hashComment     bool // '#' begins a line comment (MySQL/MariaDB)
	bracketIdent    bool // [ident] quotes identifiers with ']' escaped as ']]' (MSSQL/SQLite)
	dollarQuote     bool // $$...$$ / $tag$...$tag$ quotes strings (PostgreSQL)
	execComment     bool // /*! ... */ conditional comments execute their body (MySQL/MariaDB)
	nestedComments  bool // /* /* ... */ */ nests block comments (PostgreSQL/MSSQL only)
}

type sqlScanFlags struct {
	sawBackslashInSingle  bool
	sawHash               bool
	sawBracket            bool
	sawDollarQuote        bool
	sawNestedBlockComment bool
}

// sqlScanModeForDialect returns the canonical lexer mode for dialect.
func sqlScanModeForDialect(dialect SQLDialect) sqlScanMode {
	switch dialect {
	case DialectMySQL, DialectMariaDB:
		return sqlScanMode{
			backslashEscape: true,
			hashComment:     true,
			bracketIdent:    false,
			dollarQuote:     false,
			execComment:     true,
			nestedComments:  false,
		}
	case DialectPostgres:
		// PostgreSQL standard_conforming_strings=on: plain '...' treats '\' literally; E'...' enables escapes.
		return sqlScanMode{
			backslashEscape: false,
			hashComment:     false,
			bracketIdent:    false,
			dollarQuote:     true,
			execComment:     false,
			nestedComments:  true,
		}
	case DialectMSSQL:
		return sqlScanMode{
			backslashEscape: false,
			hashComment:     false,
			bracketIdent:    true,
			dollarQuote:     false,
			execComment:     false,
			nestedComments:  true,
		}
	default: // DialectSQLite
		return sqlScanMode{
			backslashEscape: false,
			hashComment:     false,
			bracketIdent:    true,
			dollarQuote:     false,
			execComment:     false,
			nestedComments:  false,
		}
	}
}

// SQLTokenKind classifies tokens produced by LexSQL.
type SQLTokenKind uint8

const (
	SQLTokWord SQLTokenKind = iota + 1
	SQLTokString
	SQLTokDollarString
	SQLTokIdentQuoted
	SQLTokComment
	SQLTokExecCommentOpen
	SQLTokExecCommentClose
	SQLTokSymbol
	SQLTokSemicolon
)

// SQLLexToken represents a single span emitted by LexSQL.
type SQLLexToken struct {
	Kind    SQLTokenKind
	Raw     string
	Upper   string // populated for SQLTokWord
	Depth   int    // parenthesis depth at the start of the token
	PrevSym byte   // previous non-whitespace symbol byte ('(', ',', ';', 'A', etc.)
	Start   int    // inclusive byte offset in source
	End     int    // exclusive byte offset in source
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

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isParamStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

// LexSQL tokenizes sqlText according to mode, preserving byte offsets for every token.
// Whitespace is skipped between tokens. unclosed is true when any string, quoted identifier,
// dollar-quote, block comment, or executable comment is left open at EOF.
func LexSQL(sqlText string, mode sqlScanMode) (tokens []SQLLexToken, unclosed bool, flags sqlScanFlags) {
	var (
		depth            int
		prevSym          byte
		execCommentDepth int
	)

	n := len(sqlText)
	for i := 0; i < n; {
		ch := sqlText[i]
		var next byte
		if i+1 < n {
			next = sqlText[i+1]
		}

		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}

		// Close MySQL executable comment body (/*!50000 ... */).
		if execCommentDepth > 0 && ch == '*' && next == '/' {
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokExecCommentClose,
				Raw:     sqlText[i : i+2],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 2,
			})
			execCommentDepth--
			i += 2
			continue
		}

		// Line comment: --
		if ch == '-' && next == '-' {
			start := i
			i += 2
			for i < n && sqlText[i] != '\n' {
				i++
			}
			if i < n && sqlText[i] == '\n' {
				i++
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokComment,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			continue
		}

		// MySQL '#' line comment.
		if ch == '#' {
			flags.sawHash = true
			if mode.hashComment {
				start := i
				i++
				for i < n && sqlText[i] != '\n' {
					i++
				}
				if i < n && sqlText[i] == '\n' {
					i++
				}
				tokens = append(tokens, SQLLexToken{
					Kind:    SQLTokComment,
					Raw:     sqlText[start:i],
					Depth:   depth,
					PrevSym: prevSym,
					Start:   start,
					End:     i,
				})
				continue
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokSymbol,
				Raw:     sqlText[i : i+1],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 1,
			})
			prevSym = ch
			i++
			continue
		}

		// Block comment /* ... */ or MySQL conditional executable comment /*! ... */.
		if ch == '/' && next == '*' {
			if mode.execComment && i+2 < n && sqlText[i+2] == '!' {
				start := i
				i += 3
				for i < n && sqlText[i] >= '0' && sqlText[i] <= '9' {
					i++
				}
				tokens = append(tokens, SQLLexToken{
					Kind:    SQLTokExecCommentOpen,
					Raw:     sqlText[start:i],
					Depth:   depth,
					PrevSym: prevSym,
					Start:   start,
					End:     i,
				})
				execCommentDepth++
				continue
			}
			start := i
			i += 2
			commentDepth := 1
			for i < n && commentDepth > 0 {
				if sqlText[i] == '/' && i+1 < n && sqlText[i+1] == '*' {
					flags.sawNestedBlockComment = true
					if mode.nestedComments {
						commentDepth++
						i += 2
						continue
					}
				}
				if sqlText[i] == '*' && i+1 < n && sqlText[i+1] == '/' {
					commentDepth--
					i += 2
					continue
				}
				i++
			}
			if commentDepth != 0 {
				unclosed = true
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokComment,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			continue
		}

		// PostgreSQL E'...' / e'...' escape string literal.
		if (ch == 'E' || ch == 'e') && next == '\'' && prevSym != 'A' {
			start := i
			i += 2
			closed := false
			for i < n {
				c := sqlText[i]
				if c == '\\' {
					flags.sawBackslashInSingle = true
					if i+1 < n {
						i += 2
						continue
					}
					i++
					break
				}
				if c == '\'' {
					if i+1 < n && sqlText[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				unclosed = true
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokString,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			prevSym = '\''
			continue
		}

		// Single-quoted string literal.
		if ch == '\'' {
			start := i
			i++
			closed := false
			for i < n {
				c := sqlText[i]
				if c == '\\' {
					flags.sawBackslashInSingle = true
					if mode.backslashEscape && i+1 < n {
						i += 2
						continue
					}
				}
				if c == '\'' {
					if i+1 < n && sqlText[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				unclosed = true
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokString,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			prevSym = '\''
			continue
		}

		// Double-quoted identifier / string literal.
		if ch == '"' {
			start := i
			i++
			closed := false
			for i < n {
				if sqlText[i] == '"' {
					if i+1 < n && sqlText[i+1] == '"' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				unclosed = true
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokIdentQuoted,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			prevSym = '"'
			continue
		}

		// Backtick-quoted identifier (MySQL/MariaDB/SQLite).
		if ch == '`' {
			start := i
			i++
			closed := false
			for i < n {
				if sqlText[i] == '`' {
					if i+1 < n && sqlText[i+1] == '`' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				unclosed = true
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokIdentQuoted,
				Raw:     sqlText[start:i],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			prevSym = '`'
			continue
		}

		// Bracket-quoted identifier (MSSQL / SQLite).
		if ch == '[' {
			flags.sawBracket = true
			if mode.bracketIdent {
				start := i
				i++
				closed := false
				for i < n {
					if sqlText[i] == ']' {
						if i+1 < n && sqlText[i+1] == ']' {
							i += 2
							continue
						}
						i++
						closed = true
						break
					}
					i++
				}
				if !closed {
					unclosed = true
				}
				tokens = append(tokens, SQLLexToken{
					Kind:    SQLTokIdentQuoted,
					Raw:     sqlText[start:i],
					Depth:   depth,
					PrevSym: prevSym,
					Start:   start,
					End:     i,
				})
				prevSym = ']'
				continue
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokSymbol,
				Raw:     sqlText[i : i+1],
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 1,
			})
			prevSym = ch
			i++
			continue
		}

		// PostgreSQL dollar-quoted string literal ($$...$$ or $tag$...$tag$).
		if ch == '$' {
			if tagLen := matchDollarTag(sqlText, i); tagLen > 0 {
				flags.sawDollarQuote = true
				if mode.dollarQuote {
					start := i
					tag := sqlText[i : i+tagLen]
					i += tagLen
					endIdx := strings.Index(sqlText[i:], tag)
					if endIdx < 0 {
						unclosed = true
						i = n
					} else {
						i += endIdx + tagLen
					}
					tokens = append(tokens, SQLLexToken{
						Kind:    SQLTokDollarString,
						Raw:     sqlText[start:i],
						Depth:   depth,
						PrevSym: prevSym,
						Start:   start,
						End:     i,
					})
					prevSym = '$'
					continue
				}
			}
		}

		// Statement separator.
		if ch == ';' {
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokSemicolon,
				Raw:     ";",
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 1,
			})
			depth = 0
			prevSym = 0
			i++
			continue
		}

		// Parentheses.
		if ch == '(' {
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokSymbol,
				Raw:     "(",
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 1,
			})
			depth++
			prevSym = '('
			i++
			continue
		}
		if ch == ')' {
			if depth > 0 {
				depth--
			}
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokSymbol,
				Raw:     ")",
				Depth:   depth,
				PrevSym: prevSym,
				Start:   i,
				End:     i + 1,
			})
			prevSym = ')'
			i++
			continue
		}

		// Word / identifier / keyword.
		if isIdentByte(ch) {
			start := i
			i++
			for i < n && isIdentByte(sqlText[i]) {
				i++
			}
			raw := sqlText[start:i]
			tokens = append(tokens, SQLLexToken{
				Kind:    SQLTokWord,
				Raw:     raw,
				Upper:   strings.ToUpper(raw),
				Depth:   depth,
				PrevSym: prevSym,
				Start:   start,
				End:     i,
			})
			prevSym = 'A'
			continue
		}

		// Single-byte symbol (including '=', ':', '.', ',', etc.).
		tokens = append(tokens, SQLLexToken{
			Kind:    SQLTokSymbol,
			Raw:     sqlText[i : i+1],
			Depth:   depth,
			PrevSym: prevSym,
			Start:   i,
			End:     i + 1,
		})
		prevSym = ch
		i++
	}

	if execCommentDepth > 0 {
		unclosed = true
	}
	return tokens, unclosed, flags
}

// checkBalancedParensWithLexer verifies balanced parentheses and closed literals/identifiers via LexSQL.
func checkBalancedParensWithLexer(s string, mode sqlScanMode) error {
	tokens, unclosed, _ := LexSQL(s, mode)
	if unclosed {
		return fmt.Errorf("blocked: WHERE filter contains unterminated quote or identifier")
	}
	depth := 0
	for _, tok := range tokens {
		if tok.Kind != SQLTokSymbol {
			continue
		}
		switch tok.Raw {
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return fmt.Errorf("blocked: WHERE filter has unbalanced parentheses")
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("blocked: WHERE filter has unbalanced parentheses")
	}
	return nil
}
