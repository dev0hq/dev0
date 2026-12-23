package db

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	exportBufSize       = 64 * 1024
	exportProgressEvery = 250
)

// ExportProgress reports incremental progress while streaming query rows to disk.
type ExportProgress struct {
	Rows    int64  `json:"rows"`
	Bytes   int64  `json:"bytes"`
	Format  string `json:"format"`
	OutPath string `json:"outPath"`
	Done    bool   `json:"done,omitempty"`
}

// ExportResult summarizes a completed streaming disk export.
type ExportResult struct {
	OutPath    string `json:"outPath"`
	Format     string `json:"format"`
	Rows       int64  `json:"rows"`
	Bytes      int64  `json:"bytes"`
	DurationMs int64  `json:"durationMs"`
}

type countingWriter struct {
	bw    *bufio.Writer
	bytes int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.bw.Write(p)
	c.bytes += int64(n)
	return n, err
}

func (c *countingWriter) WriteString(s string) (int, error) {
	n, err := c.bw.WriteString(s)
	c.bytes += int64(n)
	return n, err
}

func (c *countingWriter) WriteByte(b byte) error {
	if err := c.bw.WriteByte(b); err != nil {
		return err
	}
	c.bytes++
	return nil
}

// StreamExportQuery streams query results directly to outPath in csv, json, or sql format
// without buffering all rows in memory. It writes to a temp file in the destination directory,
// flushes, fsyncs, closes, and atomically renames onto outPath (matching fsutil.WriteAtomicTemp).
func StreamExportQuery(
	ctx context.Context,
	handle *sql.DB,
	engine string,
	query string,
	format string,
	outPath string,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	if handle == nil {
		return ExportResult{}, fmt.Errorf("database handle is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	fmtLower := strings.ToLower(strings.TrimSpace(format))
	switch fmtLower {
	case "csv", "json", "sql":
	default:
		return ExportResult{}, fmt.Errorf("unsupported export format %q (expected csv, json, or sql)", format)
	}
	trimmedQuery := strings.TrimSpace(query)
	if trimmedQuery == "" {
		return ExportResult{}, fmt.Errorf("export query is empty")
	}
	if strings.ContainsAny(outPath, "\x00\r\n") || strings.TrimSpace(outPath) == "" {
		return ExportResult{}, fmt.Errorf("invalid export output path")
	}
	cleanOut := filepath.Clean(strings.TrimSpace(outPath))
	dir := filepath.Dir(cleanOut)
	info, err := os.Stat(dir)
	if err != nil {
		return ExportResult{}, fmt.Errorf("export destination directory: %w", err)
	}
	if !info.IsDir() {
		return ExportResult{}, fmt.Errorf("export destination parent is not a directory")
	}

	start := time.Now()
	rows, err := handle.QueryContext(ctx, trimmedQuery)
	if err != nil {
		return ExportResult{}, err
	}
	defer func() { _ = rows.Close() }()

	cols, err := rows.Columns()
	if err != nil {
		return ExportResult{}, err
	}

	tmp, err := os.CreateTemp(dir, ".dev0-export-*.tmp")
	if err != nil {
		return ExportResult{}, fmt.Errorf("create temp export file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}

	bw := bufio.NewWriterSize(tmp, exportBufSize)
	cw := &countingWriter{bw: bw}
	var rowCount int64

	emit := func(done bool) {
		if onProgress != nil {
			onProgress(ExportProgress{
				Rows:    rowCount,
				Bytes:   cw.bytes,
				Format:  fmtLower,
				OutPath: cleanOut,
				Done:    done,
			})
		}
	}

	switch fmtLower {
	case "csv":
		rowCount, err = streamExportCSV(ctx, rows, cols, cw, emit)
	case "json":
		rowCount, err = streamExportJSON(ctx, rows, cols, cw, emit)
	case "sql":
		tableName := extractExportTableName(trimmedQuery)
		rowCount, err = streamExportSQL(ctx, rows, cols, engine, tableName, cw, emit)
	}
	if err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}
	if err := rows.Err(); err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}
	if err := bw.Flush(); err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return ExportResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return ExportResult{}, err
	}
	if err := os.Rename(tmpName, cleanOut); err != nil {
		return ExportResult{}, err
	}
	cleanup = false
	emit(true)

	return ExportResult{
		OutPath:    cleanOut,
		Format:     fmtLower,
		Rows:       rowCount,
		Bytes:      cw.bytes,
		DurationMs: time.Since(start).Milliseconds(),
	}, nil
}

// StreamExportQuery acquires a pooled handle for conn, enforces read-only + safe-mode validation,
// and streams query results directly to outPath.
func (m *Manager) StreamExportQuery(
	ctx context.Context,
	conn store.DBConnection,
	password string,
	query string,
	format string,
	outPath string,
	onProgress func(ExportProgress),
) (ExportResult, error) {
	if err := ValidateQuery(query, true, true); err != nil {
		return ExportResult{}, err
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return ExportResult{}, err
	}
	defer release()
	return StreamExportQuery(ctx, handle, conn.Engine, query, format, outPath, onProgress)
}

func streamExportCSV(
	ctx context.Context,
	rows *sql.Rows,
	cols []string,
	cw *countingWriter,
	emit func(bool),
) (int64, error) {
	w := csv.NewWriter(cw)
	hdr := make([]string, len(cols))
	for i, c := range cols {
		hdr[i] = sanitizeCSVCell(c)
	}
	if err := w.Write(hdr); err != nil {
		return 0, err
	}

	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	rec := make([]string, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}

	var count int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return count, err
		}
		for i, v := range raw {
			switch val := v.(type) {
			case nil:
				rec[i] = ""
			case []byte:
				rec[i] = sanitizeCSVCell(string(val))
			case time.Time:
				rec[i] = sanitizeCSVCell(val.Format(time.RFC3339))
			default:
				rec[i] = sanitizeCSVCell(fmt.Sprint(val))
			}
		}
		if err := w.Write(rec); err != nil {
			return count, err
		}
		count++
		if count%exportProgressEvery == 0 {
			w.Flush()
			if err := w.Error(); err != nil {
				return count, err
			}
			emit(false)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return count, err
	}
	return count, nil
}

func streamExportJSON(
	ctx context.Context,
	rows *sql.Rows,
	cols []string,
	cw *countingWriter,
	emit func(bool),
) (int64, error) {
	if _, err := cw.WriteString("["); err != nil {
		return 0, err
	}
	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}
	obj := make(map[string]any, len(cols))
	var count int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return count, err
		}
		clear(obj)
		for i, col := range cols {
			switch val := raw[i].(type) {
			case []byte:
				if utf8.Valid(val) {
					obj[col] = string(val)
				} else {
					obj[col] = "0x" + hex.EncodeToString(val)
				}
			default:
				obj[col] = val
			}
		}
		b, err := json.Marshal(obj)
		if err != nil {
			return count, err
		}
		if count > 0 {
			if _, err := cw.WriteString(",\n  "); err != nil {
				return count, err
			}
		} else {
			if _, err := cw.WriteString("\n  "); err != nil {
				return count, err
			}
		}
		if _, err := cw.Write(b); err != nil {
			return count, err
		}
		count++
		if count%exportProgressEvery == 0 {
			emit(false)
		}
	}
	if count > 0 {
		if _, err := cw.WriteString("\n]\n"); err != nil {
			return count, err
		}
	} else {
		if _, err := cw.WriteString("]\n"); err != nil {
			return count, err
		}
	}
	return count, nil
}

func streamExportSQL(
	ctx context.Context,
	rows *sql.Rows,
	cols []string,
	engine string,
	tableName string,
	cw *countingWriter,
	emit func(bool),
) (int64, error) {
	qTable := quoteExportIdent(engine, tableName)
	qCols := make([]string, len(cols))
	for i, c := range cols {
		qCols[i] = quoteExportIdent(engine, c)
	}
	prefix := "INSERT INTO " + qTable + " (" + strings.Join(qCols, ", ") + ") VALUES ("

	raw := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range raw {
		ptrs[i] = &raw[i]
	}

	var count int64
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		for i := range raw {
			raw[i] = nil
		}
		if err := rows.Scan(ptrs...); err != nil {
			return count, err
		}
		if _, err := cw.WriteString(prefix); err != nil {
			return count, err
		}
		for i, v := range raw {
			if i > 0 {
				if _, err := cw.WriteString(", "); err != nil {
					return count, err
				}
			}
			if _, err := cw.WriteString(formatSQLLiteral(engine, v)); err != nil {
				return count, err
			}
		}
		if _, err := cw.WriteString(");\n"); err != nil {
			return count, err
		}
		count++
		if count%exportProgressEvery == 0 {
			emit(false)
		}
	}
	return count, nil
}

func quoteExportIdent(engine, ident string) string {
	cleaned := strings.ReplaceAll(ident, "\x00", "")
	if cleaned == "" {
		cleaned = "col"
	}
	if isMySQLFamily(engine) {
		return "`" + strings.ReplaceAll(cleaned, "`", "``") + "`"
	}
	if isMSSQL(engine) {
		return quoteMSSQLIdent(cleaned)
	}
	return `"` + strings.ReplaceAll(cleaned, `"`, `""`) + `"`
}

func formatSQLLiteral(engine string, v any) string {
	eng := strings.ToLower(strings.TrimSpace(engine))
	switch val := v.(type) {
	case nil:
		return "NULL"
	case bool:
		if val {
			return "TRUE"
		}
		return "FALSE"
	case int:
		return strconv.Itoa(val)
	case int8:
		return strconv.FormatInt(int64(val), 10)
	case int16:
		return strconv.FormatInt(int64(val), 10)
	case int32:
		return strconv.FormatInt(int64(val), 10)
	case int64:
		return strconv.FormatInt(val, 10)
	case uint:
		return strconv.FormatUint(uint64(val), 10)
	case uint8:
		return strconv.FormatUint(uint64(val), 10)
	case uint16:
		return strconv.FormatUint(uint64(val), 10)
	case uint32:
		return strconv.FormatUint(uint64(val), 10)
	case uint64:
		return strconv.FormatUint(val, 10)
	case float32:
		f := float64(val)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "NULL"
		}
		return strconv.FormatFloat(f, 'g', -1, 32)
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return "NULL"
		}
		return strconv.FormatFloat(val, 'g', -1, 64)
	case time.Time:
		return "'" + val.UTC().Format("2006-01-02 15:04:05") + "'"
	case []byte:
		if !utf8.Valid(val) {
			switch eng {
			case "postgres":
				return "'\\x" + hex.EncodeToString(val) + "'"
			default:
				return "X'" + hex.EncodeToString(val) + "'"
			}
		}
		return quoteSQLString(eng, string(val))
	case string:
		return quoteSQLString(eng, val)
	default:
		return quoteSQLString(eng, fmt.Sprint(val))
	}
}

func quoteSQLString(engine, s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	switch engine {
	case "mysql", "mariadb":
		r := strings.NewReplacer(
			`\`, `\\`,
			`'`, `''`,
			"\n", `\n`,
			"\r", `\r`,
			"\x1a", `\Z`,
		)
		return "'" + r.Replace(s) + "'"
	case "postgres":
		if strings.ContainsAny(s, "\\\n\r") {
			r := strings.NewReplacer(
				`\`, `\\`,
				`'`, `''`,
				"\n", `\n`,
				"\r", `\r`,
			)
			return "E'" + r.Replace(s) + "'"
		}
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	default:
		return "'" + strings.ReplaceAll(s, "'", "''") + "'"
	}
}

var exportFromRe = regexp.MustCompile("(?i)\\bFROM\\s+[`\"]?([a-zA-Z_][a-zA-Z0-9_]*)[`\"]?")

func extractExportTableName(query string) string {
	if m := exportFromRe.FindStringSubmatch(query); len(m) == 2 && m[1] != "" {
		return m[1]
	}
	return "export_table"
}
