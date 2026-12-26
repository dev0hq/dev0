package db

import (
	"fmt"
	"strings"
)

func isParamStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_'
}

func isParamCont(b byte) bool {
	return isParamStart(b) || (b >= '0' && b <= '9')
}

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
// quoted identifiers, and comments. It rejects malformed parameter names, missing
// parameters, NUL bytes, and unterminated strings or comments.
func BindNamedParams(sqlText string, params map[string]string) (string, error) {
	for k := range params {
		if !identRe.MatchString(k) {
			return "", fmt.Errorf("malformed parameter name %q", k)
		}
	}

	var (
		out            strings.Builder
		inSingle       bool
		inSingleEscape bool
		inDouble       bool
		inBacktick     bool
		inLineComment  bool
		inBlockComment bool
		dollarTag      string
		prevSym        byte
	)
	out.Grow(len(sqlText) + len(params)*8)

	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		var next byte
		if i+1 < len(sqlText) {
			next = sqlText[i+1]
		}

		if inLineComment {
			out.WriteByte(ch)
			if ch == '\n' {
				inLineComment = false
			}
			continue
		}
		if inBlockComment {
			out.WriteByte(ch)
			if ch == '*' && next == '/' {
				out.WriteByte(next)
				inBlockComment = false
				i++
			}
			continue
		}
		if dollarTag != "" {
			if ch == '$' && strings.HasPrefix(sqlText[i:], dollarTag) {
				out.WriteString(dollarTag)
				i += len(dollarTag) - 1
				dollarTag = ""
				prevSym = '$'
				continue
			}
			out.WriteByte(ch)
			continue
		}
		if inSingle {
			out.WriteByte(ch)
			if inSingleEscape && ch == '\\' && next != 0 {
				out.WriteByte(next)
				i++
				continue
			}
			if ch == '\'' {
				if next == '\'' {
					out.WriteByte(next)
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
			out.WriteByte(ch)
			if ch == '"' {
				if next == '"' {
					out.WriteByte(next)
					i++
				} else {
					inDouble = false
					prevSym = '"'
				}
			}
			continue
		}
		if inBacktick {
			out.WriteByte(ch)
			if ch == '`' {
				if next == '`' {
					out.WriteByte(next)
					i++
				} else {
					inBacktick = false
					prevSym = '`'
				}
			}
			continue
		}

		// Outside strings, identifiers, and comments.
		if ch == '-' && next == '-' {
			out.WriteString("--")
			inLineComment = true
			i++
			continue
		}
		if ch == '#' {
			out.WriteByte(ch)
			inLineComment = true
			continue
		}
		if ch == '/' && next == '*' {
			out.WriteString("/*")
			inBlockComment = true
			i++
			continue
		}
		if (ch == 'E' || ch == 'e') && next == '\'' && prevSym != 'A' {
			out.WriteByte(ch)
			out.WriteByte(next)
			inSingle = true
			inSingleEscape = true
			i++
			continue
		}
		if ch == '\'' {
			out.WriteByte(ch)
			inSingle = true
			inSingleEscape = true
			continue
		}
		if ch == '"' {
			out.WriteByte(ch)
			inDouble = true
			continue
		}
		if ch == '`' {
			out.WriteByte(ch)
			inBacktick = true
			continue
		}
		if ch == '$' {
			if tagLen := matchDollarTag(sqlText, i); tagLen > 0 {
				dollarTag = sqlText[i : i+tagLen]
				out.WriteString(dollarTag)
				i += tagLen - 1
				continue
			}
		}

		if ch == ':' {
			// Preserve PostgreSQL type casts (::) and assignment operators (:=).
			if next == ':' || next == '=' {
				out.WriteByte(ch)
				out.WriteByte(next)
				prevSym = next
				i++
				continue
			}
			if isParamStart(next) {
				start := i + 1
				end := start + 1
				for end < len(sqlText) && isParamCont(sqlText[end]) {
					end++
				}
				name := sqlText[start:end]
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
				out.WriteString(lit)
				i = end - 1
				prevSym = '\''
				continue
			}
			if next != 0 && next != ' ' && next != '\t' && next != '\r' && next != '\n' &&
				(prevSym == 0 || prevSym == '=' || prevSym == '(' || prevSym == ',' || prevSym == '<' || prevSym == '>') {
				return "", fmt.Errorf("malformed named parameter near %q", sqlText[i:min(len(sqlText), i+16)])
			}
			out.WriteByte(ch)
			prevSym = ':'
			continue
		}

		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			out.WriteByte(ch)
			continue
		}
		if isIdentByte(ch) {
			out.WriteByte(ch)
			prevSym = 'A'
			continue
		}
		out.WriteByte(ch)
		prevSym = ch
	}

	if inSingle || inDouble || inBacktick || inBlockComment || dollarTag != "" {
		return "", fmt.Errorf("SQL contains unterminated string literal or comment")
	}
	return out.String(), nil
}
