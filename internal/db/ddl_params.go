package db

import (
	"fmt"
	"strings"
)

// quoteSQLStringLiteral escapes a parameter value as a single-quoted SQL string literal
// that remains safe on MySQL, PostgreSQL, and SQLite and stays compatible with ValidateQuery.
func quoteSQLStringLiteral(val string) (string, error) {
	if strings.IndexByte(val, 0) >= 0 {
		return "", fmt.Errorf("parameter value contains NUL byte")
	}
	escaped := strings.ReplaceAll(val, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `'`, `''`)
	return "'" + escaped + "'", nil
}

// BindNamedParams safely replaces :name placeholders outside SQL string literals,
// quoted identifiers, dollar-quoted blocks, and comments using the shared SQL lexer.
// It rejects malformed parameter names, missing parameters, NUL bytes, and unterminated
// strings, identifiers, or comments.
func BindNamedParams(sqlText string, params map[string]string) (string, error) {
	for k := range params {
		if !identRe.MatchString(k) {
			return "", fmt.Errorf("malformed parameter name %q", k)
		}
	}

	mode := sqlScanMode{
		backslashEscape: true,
		hashComment:     true,
		bracketIdent:    true,
		dollarQuote:     true,
		execComment:     false,
	}
	tokens, unclosed, _ := LexSQL(sqlText, mode)
	if unclosed {
		return "", fmt.Errorf("SQL contains unterminated string literal or comment")
	}

	var out strings.Builder
	out.Grow(len(sqlText) + len(params)*8)
	cursor := 0

	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind != SQLTokSymbol || tok.Raw != ":" {
			continue
		}
		// Preserve PostgreSQL type casts (::) and assignment operators (:=).
		if i+1 < len(tokens) && tokens[i+1].Start == tok.End && tokens[i+1].Kind == SQLTokSymbol &&
			(tokens[i+1].Raw == ":" || tokens[i+1].Raw == "=") {
			i++
			continue
		}
		if i+1 < len(tokens) && tokens[i+1].Start == tok.End && tokens[i+1].Kind == SQLTokWord &&
			len(tokens[i+1].Raw) > 0 && isParamStart(tokens[i+1].Raw[0]) {
			nameTok := tokens[i+1]
			name := nameTok.Raw
			if !identRe.MatchString(name) {
				return "", fmt.Errorf("malformed named parameter :%s", name)
			}
			val, ok := params[name]
			if !ok {
				return "", fmt.Errorf("missing value for named parameter :%s", name)
			}
			lit, err := quoteSQLStringLiteral(val)
			if err != nil {
				return "", fmt.Errorf("parameter :%s: %w", name, err)
			}
			out.WriteString(sqlText[cursor:tok.Start])
			out.WriteString(lit)
			cursor = nameTok.End
			i++
			continue
		}
		if tok.End < len(sqlText) {
			next := sqlText[tok.End]
			if next != ' ' && next != '\t' && next != '\r' && next != '\n' &&
				(tok.PrevSym == 0 || tok.PrevSym == '=' || tok.PrevSym == '(' || tok.PrevSym == ',' || tok.PrevSym == '<' || tok.PrevSym == '>') {
				return "", fmt.Errorf("malformed named parameter near %q", sqlText[tok.Start:min(len(sqlText), tok.Start+16)])
			}
		}
	}

	out.WriteString(sqlText[cursor:])
	return out.String(), nil
}
