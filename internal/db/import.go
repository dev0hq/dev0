package db

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxSQLStatementBytes = 16 << 20 // 16 MiB per statement
	maxImportFileBytes   = 64 << 20 // 64 MiB total import file cap
)

// ImportResult summarizes a .sql dump import.
type ImportResult struct {
	FilePath   string `json:"filePath"`
	Statements int    `json:"statements"`
	DurationMs int64  `json:"durationMs"`
}

var validDBNameRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

func readByteNorm(r *bufio.Reader) (byte, error) {
	b, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	if b == '\r' {
		if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '\n' {
			_, _ = r.ReadByte()
			return '\n', nil
		}
	}
	return b, nil
}

func eqFoldASCII(b, lower byte) bool {
	if b >= 'A' && b <= 'Z' {
		b += 'a' - 'A'
	}
	return b == lower
}

func isDelimiterPrefix(first byte, rest []byte) bool {
	const keyword = "delimiter "
	if len(rest) < len(keyword)-1 || !eqFoldASCII(first, keyword[0]) {
		return false
	}
	for i := 1; i < len(keyword); i++ {
		if !eqFoldASCII(rest[i-1], keyword[i]) {
			return false
		}
	}
	return true
}

func writeStmtByte(cur *strings.Builder, b byte) error {
	if cur.Len()+1 > maxSQLStatementBytes {
		return fmt.Errorf("SQL statement exceeds %d MiB limit", maxSQLStatementBytes>>20)
	}
	cur.WriteByte(b)
	return nil
}

// splitSQLStream streams SQL statements from r into emit, keeping memory O(single statement).
func splitSQLStream(r *bufio.Reader, emit func(stmt string) error) error {
	delimiter := ";"
	var cur strings.Builder

	inSingle := false
	inDouble := false
	inBacktick := false
	inLineComment := false
	inBlockComment := false
	atLineStart := true

	for {
		ch, err := readByteNorm(r)
		if err != nil {
			if err != io.EOF {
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

		if !inSingle && !inDouble && !inBacktick {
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
								if lerr != io.EOF {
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
			if ch == '#' {
				inLineComment = true
				atLineStart = false
				continue
			}
			if ch == '/' {
				if next, perr := r.Peek(1); perr == nil && len(next) == 1 && next[0] == '*' {
					_, _ = r.ReadByte()
					inBlockComment = true
					atLineStart = false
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
					continue
				}
			}
		}

		if ch == '\\' && (inSingle || inDouble) {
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
			if nerr != io.EOF {
				return nerr
			}
		}

		if ch == '\'' && !inDouble && !inBacktick {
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
			}
			inSingle = !inSingle
		} else if ch == '"' && !inSingle && !inBacktick {
			inDouble = !inDouble
		} else if ch == '`' && !inSingle && !inDouble {
			inBacktick = !inBacktick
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

// SplitSQLStatements splits a SQL dump safely respecting quotes, escapes, comments, and DELIMITER.
func SplitSQLStatements(sqlText string) []string {
	var stmts []string
	r := bufio.NewReaderSize(strings.NewReader(sqlText), 64*1024)
	_ = splitSQLStream(r, func(stmt string) error {
		stmts = append(stmts, stmt)
		return nil
	})
	return stmts
}

// ImportSQLFile streams and executes every statement from a local .sql dump against conn.
func (m *Manager) ImportSQLFile(conn store.DBConnection, password, filePath string) (ImportResult, error) {
	if conn.ReadOnly {
		return ImportResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	info, err := os.Lstat(filePath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("stat SQL file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ImportResult{}, fmt.Errorf("refusing symlink SQL file %q", filePath)
	}
	if !info.Mode().IsRegular() {
		return ImportResult{}, fmt.Errorf("SQL import path %q is not a regular file", filePath)
	}
	if info.Size() > maxImportFileBytes {
		return ImportResult{}, fmt.Errorf("SQL file exceeds %d MiB limit", maxImportFileBytes>>20)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return ImportResult{}, fmt.Errorf("open SQL file: %w", err)
	}
	defer func() { _ = f.Close() }()
	return m.importSQLReader(conn, password, filePath, io.LimitReader(f, maxImportFileBytes+1))
}

// ImportSQLText executes raw SQL dump content (used by both file picker and drag-and-drop).
func (m *Manager) ImportSQLText(conn store.DBConnection, password, sourceLabel, sqlText string) (ImportResult, error) {
	if conn.ReadOnly {
		return ImportResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if int64(len(sqlText)) > maxImportFileBytes {
		return ImportResult{}, fmt.Errorf("SQL text exceeds %d MiB limit", maxImportFileBytes>>20)
	}
	return m.importSQLReader(conn, password, sourceLabel, strings.NewReader(sqlText))
}

func (m *Manager) importSQLReader(conn store.DBConnection, password, sourceLabel string, src io.Reader) (ImportResult, error) {
	if conn.ReadOnly {
		return ImportResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	start := time.Now()
	useTx := strings.EqualFold(conn.Engine, "sqlite") || strings.EqualFold(conn.Engine, "postgres")
	var (
		handle interface{ Close() error }
		execFn func(stmt string) error
		txRoll func()
		txComm func() error
		count  int
	)
	defer func() {
		if txRoll != nil {
			txRoll()
		}
		if handle != nil {
			_ = handle.Close()
		}
	}()

	reader := bufio.NewReaderSize(src, 64*1024)
	err := splitSQLStream(reader, func(stmt string) error {
		if handle == nil {
			dbHandle, err := m.open(conn, password)
			if err != nil {
				return err
			}
			handle = dbHandle
			if useTx {
				tx, err := dbHandle.BeginTx(ctx, nil)
				if err != nil {
					return err
				}
				txRoll = func() { _ = tx.Rollback() }
				txComm = tx.Commit
				execFn = func(s string) error {
					_, err := tx.ExecContext(ctx, s)
					return err
				}
			} else {
				execFn = func(s string) error {
					_, err := dbHandle.ExecContext(ctx, s)
					return err
				}
			}
		}
		count++
		if err := execFn(stmt); err != nil {
			return fmt.Errorf("statement %d failed: %w", count, err)
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	if txComm != nil {
		if err := txComm(); err != nil {
			return ImportResult{}, err
		}
		txRoll = nil
	}
	return ImportResult{
		FilePath:   sourceLabel,
		Statements: count,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// CreateDatabase creates a validated database name on mysql or postgres connections.
func (m *Manager) CreateDatabase(conn store.DBConnection, password, dbName string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	clean := strings.TrimSpace(dbName)
	if !validDBNameRe.MatchString(clean) {
		return fmt.Errorf("invalid database name %q", dbName)
	}
	switch strings.ToLower(conn.Engine) {
	case "mysql":
		rootConn := conn
		rootConn.DatabaseName = ""
		handle, err := m.open(rootConn, password)
		if err != nil {
			return err
		}
		defer func() { _ = handle.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err = handle.ExecContext(ctx, fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s`", clean))
		return err
	case "postgres":
		rootConn := conn
		if rootConn.DatabaseName == "" {
			rootConn.DatabaseName = "postgres"
		}
		handle, err := m.open(rootConn, password)
		if err != nil {
			return err
		}
		defer func() { _ = handle.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err = handle.ExecContext(ctx, fmt.Sprintf(`CREATE DATABASE "%s"`, clean))
		return err
	default:
		return fmt.Errorf("CreateDatabase not supported for engine %q", conn.Engine)
	}
}
