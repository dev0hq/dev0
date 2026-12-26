package db

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// peekDollarTagFromReader checks whether r starts with a PostgreSQL dollar-quote delimiter
// given its first '$' byte has already been consumed. It returns the full tag (e.g. "$$", "$fn$")
// without consuming it if valid, or "" otherwise.
func peekDollarTagFromReader(r *bufio.Reader) string {
	peek, _ := r.Peek(64)
	if len(peek) == 0 {
		return ""
	}
	if peek[0] == '$' {
		return "$$"
	}
	if !isDollarTagStart(peek[0]) {
		return ""
	}
	for i := 1; i < len(peek); i++ {
		if peek[i] == '$' {
			return "$" + string(peek[:i+1])
		}
		if !isDollarTagCont(peek[i]) {
			return ""
		}
	}
	return ""
}

// splitSQLStreamForDialect streams SQL statements from r into emit using dialect-aware
// quote, comment, PostgreSQL dollar-quoting ($$ / $tag$), standard-conforming string,
// and DELIMITER handling while keeping memory O(single statement).
func splitSQLStreamForDialect(r *bufio.Reader, dialect SQLDialect, emit func(stmt string) error) error {
	mode := sqlScanModeForDialect(dialect)
	delimiter := ";"
	var cur strings.Builder

	inSingle := false
	inSingleEscape := false
	inDouble := false
	inBacktick := false
	inBracket := false
	inLineComment := false
	inBlockComment := false
	dollarTag := ""
	atLineStart := true
	prevSym := byte(0)

	for {
		ch, err := readByteNorm(r)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				return err
			}
			break
		}

		if inLineComment {
			if ch == '\n' {
				inLineComment = false
				if err := writeStmtByte(&cur, '\n'); err != nil {
					return err
				}
				atLineStart = true
			}
			continue
		}
		if inBlockComment {
			if ch == '*' {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '/' {
					_, _ = r.ReadByte()
					inBlockComment = false
					atLineStart = false
				}
			}
			continue
		}
		if dollarTag != "" {
			if ch == '$' && len(dollarTag) > 1 {
				rest := dollarTag[1:]
				peek, _ := r.Peek(len(rest))
				if len(peek) == len(rest) && string(peek) == rest {
					if cur.Len()+len(dollarTag) > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					_, _ = r.Discard(len(rest))
					cur.WriteString(dollarTag)
					atLineStart = false
					prevSym = '$'
					dollarTag = ""
					continue
				}
			}
			if err := writeStmtByte(&cur, ch); err != nil {
				return err
			}
			atLineStart = ch == '\n'
			continue
		}

		if !inSingle && !inDouble && !inBacktick && !inBracket {
			if atLineStart {
				if ch == ' ' || ch == '\t' {
					if err := writeStmtByte(&cur, ch); err != nil {
						return err
					}
					continue
				}
				if eqFoldASCII(ch, 'd') {
					peek, _ := r.Peek(9)
					if isDelimiterPrefix(ch, peek) {
						_, _ = r.Discard(9)
						var lineBuf strings.Builder
						for {
							lb, lerr := readByteNorm(r)
							if lerr != nil {
								if !errors.Is(lerr, io.EOF) {
									return lerr
								}
								break
							}
							if lb == '\n' {
								break
							}
							if lineBuf.Len() < 1024 {
								lineBuf.WriteByte(lb)
							}
						}
						parts := strings.Fields(lineBuf.String())
						if len(parts) >= 1 {
							delimiter = parts[0]
						}
						atLineStart = true
						continue
					}
				}
			}

			if ch == '-' {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '-' {
					_, _ = r.ReadByte()
					inLineComment = true
					atLineStart = false
					continue
				}
			}
			if ch == '#' && mode.hashComment {
				inLineComment = true
				atLineStart = false
				continue
			}
			if ch == '/' {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '*' {
					// Preserve MySQL executable comments /*! ... */ in the emitted statement.
					if mode.execComment {
						if peek2, p2err := r.Peek(2); p2err == nil && len(peek2) == 2 && peek2[1] == '!' {
							if err := writeStmtByte(&cur, ch); err != nil {
								return err
							}
							atLineStart = false
							prevSym = '/'
							continue
						}
					}
					_, _ = r.ReadByte()
					inBlockComment = true
					atLineStart = false
					continue
				}
			}
			if ch == '$' && mode.dollarQuote {
				if tag := peekDollarTagFromReader(r); tag != "" {
					if cur.Len()+len(tag) > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					_, _ = r.Discard(len(tag) - 1)
					cur.WriteString(tag)
					dollarTag = tag
					atLineStart = false
					prevSym = '$'
					continue
				}
			}
			if delimiter != "" && ch == delimiter[0] {
				matched := len(delimiter) == 1
				if !matched {
					peek, _ := r.Peek(len(delimiter) - 1)
					if len(peek) == len(delimiter)-1 && string(peek) == delimiter[1:] {
						_, _ = r.Discard(len(delimiter) - 1)
						matched = true
					}
				}
				if matched {
					if s := strings.TrimSpace(cur.String()); s != "" {
						if err := emit(s); err != nil {
							return err
						}
					}
					cur.Reset()
					atLineStart = false
					prevSym = 0
					continue
				}
			}
			if (ch == 'E' || ch == 'e') && prevSym != 'A' {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '\'' {
					_, _ = r.ReadByte()
					if cur.Len()+2 > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					cur.WriteByte(ch)
					cur.WriteByte('\'')
					inSingle = true
					inSingleEscape = true
					atLineStart = false
					continue
				}
			}
		}

		if ch == '\\' && ((inSingle && inSingleEscape) || (inDouble && mode.backslashEscape)) {
			next, nerr := readByteNorm(r)
			if nerr == nil {
				if cur.Len()+2 > maxSQLStatementBytes {
					return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
				}
				cur.WriteByte(ch)
				cur.WriteByte(next)
				atLineStart = next == '\n'
				continue
			}
			if !errors.Is(nerr, io.EOF) {
				return nerr
			}
		}

		if ch == '\'' && !inDouble && !inBacktick && !inBracket {
			if inSingle {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '\'' {
					_, _ = r.ReadByte()
					if cur.Len()+2 > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					cur.WriteString("''")
					atLineStart = false
					continue
				}
				inSingle = false
				inSingleEscape = false
				prevSym = '\''
			} else {
				inSingle = true
				inSingleEscape = mode.backslashEscape
			}
		} else if ch == '"' && !inSingle && !inBacktick && !inBracket {
			if inDouble {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '"' {
					_, _ = r.ReadByte()
					if cur.Len()+2 > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					cur.WriteString(`""`)
					atLineStart = false
					continue
				}
				inDouble = false
				prevSym = '"'
			} else {
				inDouble = true
			}
		} else if ch == '`' && !inSingle && !inDouble && !inBracket {
			if inBacktick {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '`' {
					_, _ = r.ReadByte()
					if cur.Len()+2 > maxSQLStatementBytes {
						return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
					}
					cur.WriteString("``")
					atLineStart = false
					continue
				}
				inBacktick = false
				prevSym = '`'
			} else {
				inBacktick = true
			}
		} else if ch == '[' && mode.bracketIdent && !inSingle && !inDouble && !inBacktick && !inBracket {
			inBracket = true
		} else if ch == ']' && inBracket {
			if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == ']' {
				_, _ = r.ReadByte()
				if cur.Len()+2 > maxSQLStatementBytes {
					return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
				}
				cur.WriteString("]]")
				atLineStart = false
				continue
			}
			inBracket = false
			prevSym = ']'
		} else if !inSingle && !inDouble && !inBacktick && !inBracket {
			if ch != ' ' && ch != '\t' && ch != '\n' {
				if isIdentByte(ch) {
					prevSym = 'A'
				} else {
					prevSym = ch
				}
			}
		}

		if err := writeStmtByte(&cur, ch); err != nil {
			return err
		}
		atLineStart = ch == '\n'
	}

	if s := strings.TrimSpace(cur.String()); s != "" {
		return emit(s)
	}
	return nil
}
