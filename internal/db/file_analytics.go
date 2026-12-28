package db

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	_ "modernc.org/sqlite" // Pure-Go SQLite driver (CGO_ENABLED=0).
)

const (
	// MaxAnalyticsFileBytes caps each input file loaded into the in-memory SQLite engine (64 MiB).
	MaxAnalyticsFileBytes = 64 << 20
	maxAnalyticsSources   = 8
	maxAnalyticsColumns   = 128
	maxAnalyticsRows      = 250000
	maxAnalyticsResult    = 2000
	maxAnalyticsLineBytes = 4 << 20
	defaultAnalyticsSec   = 10
	maxAnalyticsSec       = 30
)

var validAnalyticsTableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// AnalyticsSourceSpec describes a local CSV, JSONL, or Redis keyspace JSONL snapshot mounted as a temp SQLite table.
type AnalyticsSourceSpec struct {
	Table  string `json:"table"`
	Path   string `json:"path"`
	Format string `json:"format,omitempty"` // auto | csv | jsonl | redis_jsonl
}

// AnalyticsSourceSummary reports metadata and inferred schema for a loaded or inspected analytics file.
type AnalyticsSourceSummary struct {
	Table     string   `json:"table"`
	Path      string   `json:"path"`
	Format    string   `json:"format"`
	SizeBytes int64    `json:"sizeBytes"`
	RowCount  int      `json:"rowCount"`
	Columns   []string `json:"columns"`
	Truncated bool     `json:"truncated,omitempty"`
}

// FileAnalyticsRequest runs a read-only SQL query over one or more local files inside an in-memory SQLite instance.
type FileAnalyticsRequest struct {
	Sources    []AnalyticsSourceSpec `json:"sources"`
	SQL        string                `json:"sql"`
	MaxRows    int                   `json:"maxRows,omitempty"`
	TimeoutSec int                   `json:"timeoutSec,omitempty"`
}

// FileAnalyticsResult holds tabular rows, schema summaries, and timing from an ad-hoc file analytics query.
type FileAnalyticsResult struct {
	Columns    []string                 `json:"columns"`
	Rows       [][]any                  `json:"rows"`
	RowCount   int                      `json:"rowCount"`
	Truncated  bool                     `json:"truncated,omitempty"`
	DurationMs int64                    `json:"durationMs"`
	Sources    []AnalyticsSourceSummary `json:"sources"`
}

func validateAnalyticsFilePath(raw string) (string, os.FileInfo, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil, fmt.Errorf("analytics file path is required")
	}
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", nil, fmt.Errorf("analytics file path contains invalid control characters")
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `//`) {
		return "", nil, fmt.Errorf("UNC and network share paths are refused for local analytics")
	}
	// Check raw traversal segments before filepath.Clean collapses them.
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", nil, fmt.Errorf("path traversal ('..') is refused for local analytics")
		}
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", nil, fmt.Errorf("invalid analytics file path: %w", err)
	}
	if err := rejectSymlinkAncestors(abs); err != nil {
		return "", nil, fmt.Errorf("symlinks are refused for local analytics: %w", err)
	}
	linfo, err := os.Lstat(abs)
	if err != nil {
		return "", nil, fmt.Errorf("cannot access analytics file: %w", err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		return "", nil, fmt.Errorf("symlinks are refused for local analytics")
	}
	if !linfo.Mode().IsRegular() {
		return "", nil, fmt.Errorf("analytics source must be a regular file")
	}
	if linfo.Size() > MaxAnalyticsFileBytes {
		return "", nil, fmt.Errorf("analytics file exceeds %d MiB cap", MaxAnalyticsFileBytes>>20)
	}
	return abs, linfo, nil
}

func rejectSymlinkAncestors(abs string) error {
	cur := filepath.Clean(abs)
	for {
		info, err := os.Lstat(cur)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink component %q is not allowed", cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func sanitizeAnalyticsIdent(raw string, fallback string) string {
	s := strings.TrimSpace(raw)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = fallback
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "c_" + out
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func dedupeAnalyticsColumns(raw []string) []string {
	seen := make(map[string]int, len(raw))
	out := make([]string, 0, len(raw))
	for i, c := range raw {
		if len(out) >= maxAnalyticsColumns {
			break
		}
		base := sanitizeAnalyticsIdent(c, fmt.Sprintf("col%d", i+1))
		low := strings.ToLower(base)
		if cnt := seen[low]; cnt > 0 {
			seen[low] = cnt + 1
			base = fmt.Sprintf("%s_%d", base, cnt+1)
		} else {
			seen[low] = 1
		}
		out = append(out, base)
	}
	return out
}

func detectAnalyticsFormat(path, requested string) (string, error) {
	req := strings.ToLower(strings.TrimSpace(requested))
	switch req {
	case "csv", "jsonl", "redis_jsonl":
		return req, nil
	case "", "auto":
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".csv":
			return "csv", nil
		case ".jsonl", ".ndjson":
			return "jsonl", nil
		default:
			return "", fmt.Errorf("unable to infer format for %q (specify csv, jsonl, or redis_jsonl)", filepath.Base(path))
		}
	default:
		return "", fmt.Errorf("unsupported analytics format %q (use auto, csv, jsonl, or redis_jsonl)", requested)
	}
}

func isRedisSnapshotHeader(obj map[string]any) bool {
	if f, ok := obj["format"].(string); ok && strings.HasPrefix(f, "dev0-redis-snapshot/") {
		return true
	}
	_, hasKey := obj["key"]
	_, hasType := obj["type"]
	_, hasTTL := obj["ttlMs"]
	return hasKey && hasType && hasTTL
}

func jsonCellValue(v any) any {
	switch tv := v.(type) {
	case nil:
		return nil
	case bool:
		if tv {
			return int64(1)
		}
		return int64(0)
	case float64, int64, int, string:
		return tv
	default:
		b, err := json.Marshal(tv)
		if err != nil {
			return fmt.Sprint(tv)
		}
		return string(b)
	}
}

func parseCSVSource(path string, maxRows int) ([]string, [][]any, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = f.Close() }()

	r := csv.NewReader(bufio.NewReaderSize(f, 64<<10))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, nil, false, fmt.Errorf("CSV file is empty")
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read CSV header: %w", err)
	}
	if len(header) > maxAnalyticsColumns {
		header = header[:maxAnalyticsColumns]
	}
	cols := dedupeAnalyticsColumns(header)
	var rows [][]any
	truncated := false
	for {
		rec, rerr := r.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, nil, false, fmt.Errorf("read CSV row %d: %w", len(rows)+2, rerr)
		}
		if len(rows) >= maxRows {
			truncated = true
			break
		}
		row := make([]any, len(cols))
		for i := range cols {
			if i < len(rec) {
				row[i] = rec[i]
			}
		}
		rows = append(rows, row)
	}
	return cols, rows, truncated, nil
}

func parseJSONLSource(path, mode string, maxRows int) (string, []string, [][]any, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", nil, nil, false, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), maxAnalyticsLineBytes)

	var objects []map[string]any
	truncated := false
	detected := mode
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return "", nil, nil, false, fmt.Errorf("invalid JSONL record on line %d: %w", len(objects)+1, err)
		}
		if len(objects) == 0 && mode == "jsonl" && isRedisSnapshotHeader(obj) {
			detected = "redis_jsonl"
		}
		if len(objects) >= maxRows {
			truncated = true
			break
		}
		objects = append(objects, obj)
	}
	if err := scanner.Err(); err != nil {
		return "", nil, nil, false, fmt.Errorf("read JSONL file: %w", err)
	}
	if detected == "redis_jsonl" {
		cols := []string{"key", "type", "ttl_ms", "size_bytes", "value_preview", "value_hash", "redacted", "shard"}
		rows := make([][]any, 0, len(objects))
		for _, obj := range objects {
			rows = append(rows, []any{
				jsonCellValue(obj["key"]),
				jsonCellValue(obj["type"]),
				jsonCellValue(obj["ttlMs"]),
				jsonCellValue(obj["sizeBytes"]),
				jsonCellValue(obj["valuePreview"]),
				jsonCellValue(obj["valueHash"]),
				jsonCellValue(obj["redacted"]),
				jsonCellValue(obj["shard"]),
			})
		}
		return detected, cols, rows, truncated, nil
	}
	keySet := make(map[string]bool)
	for _, obj := range objects {
		for k := range obj {
			keySet[k] = true
		}
	}
	rawCols := make([]string, 0, len(keySet))
	for k := range keySet {
		rawCols = append(rawCols, k)
	}
	sort.Strings(rawCols)
	if len(rawCols) > maxAnalyticsColumns {
		rawCols = rawCols[:maxAnalyticsColumns]
	}
	cols := dedupeAnalyticsColumns(rawCols)
	rows := make([][]any, 0, len(objects))
	for _, obj := range objects {
		row := make([]any, len(cols))
		for i, rk := range rawCols {
			row[i] = jsonCellValue(obj[rk])
		}
		rows = append(rows, row)
	}
	return detected, cols, rows, truncated, nil
}

// InspectAnalyticsFile validates a local CSV/JSONL/Redis-snapshot file and reports its inferred schema.
func InspectAnalyticsFile(path, format string) (AnalyticsSourceSummary, error) {
	abs, info, err := validateAnalyticsFilePath(path)
	if err != nil {
		return AnalyticsSourceSummary{}, err
	}
	fmtName, err := detectAnalyticsFormat(abs, format)
	if err != nil {
		return AnalyticsSourceSummary{}, err
	}
	table := sanitizeAnalyticsIdent(strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)), "data")
	var (
		cols      []string
		rows      [][]any
		truncated bool
	)
	if fmtName == "csv" {
		cols, rows, truncated, err = parseCSVSource(abs, maxAnalyticsRows)
	} else {
		fmtName, cols, rows, truncated, err = parseJSONLSource(abs, fmtName, maxAnalyticsRows)
	}
	if err != nil {
		return AnalyticsSourceSummary{}, err
	}
	return AnalyticsSourceSummary{
		Table:     table,
		Path:      abs,
		Format:    fmtName,
		SizeBytes: info.Size(),
		RowCount:  len(rows),
		Columns:   cols,
		Truncated: truncated,
	}, nil
}

func loadTableIntoSQLite(ctx context.Context, conn *sql.DB, table string, cols []string, rows [][]any) error {
	if !validAnalyticsTableRe.MatchString(table) {
		return fmt.Errorf("invalid table identifier %q (use letters, digits, underscores)", table)
	}
	if len(cols) == 0 {
		return fmt.Errorf("source %q has no columns", table)
	}
	colDefs := make([]string, len(cols))
	placeholders := make([]string, len(cols))
	colNames := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
		colDefs[i] = colNames[i] + " TEXT"
		placeholders[i] = "?"
	}
	createSQL := fmt.Sprintf(`CREATE TABLE "%s" (%s)`, table, strings.Join(colDefs, ", "))
	if _, err := conn.ExecContext(ctx, createSQL); err != nil {
		return fmt.Errorf("create temp table %q: %w", table, err)
	}
	if len(rows) == 0 {
		return nil
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	insertSQL := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, table, strings.Join(colNames, ", "), strings.Join(placeholders, ", "))
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RunFileAnalyticsQuery mounts validated local CSV/JSONL/Redis-snapshot files into an isolated
// pure-Go in-memory SQLite instance and executes a read-only SQL query (zero CGO, zero Docker).
func RunFileAnalyticsQuery(parentCtx context.Context, req FileAnalyticsRequest) (FileAnalyticsResult, error) {
	if len(req.Sources) == 0 {
		return FileAnalyticsResult{}, fmt.Errorf("at least one analytics source file is required")
	}
	if len(req.Sources) > maxAnalyticsSources {
		return FileAnalyticsResult{}, fmt.Errorf("at most %d analytics sources are allowed per query", maxAnalyticsSources)
	}
	sqlText := strings.TrimSpace(req.SQL)
	if sqlText == "" {
		return FileAnalyticsResult{}, fmt.Errorf("SQL query is required")
	}
	if err := ValidateQuery(sqlText, true, true); err != nil {
		return FileAnalyticsResult{}, err
	}
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	sec := req.TimeoutSec
	if sec <= 0 {
		sec = defaultAnalyticsSec
	}
	if sec > maxAnalyticsSec {
		sec = maxAnalyticsSec
	}
	ctx, cancel := context.WithTimeout(parentCtx, time.Duration(sec)*time.Second)
	defer cancel()

	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > maxAnalyticsResult {
		maxRows = maxAnalyticsResult
	}
	start := time.Now()

	mem, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return FileAnalyticsResult{}, fmt.Errorf("open in-memory analytics engine: %w", err)
	}
	defer func() { _ = mem.Close() }()
	mem.SetMaxOpenConns(1)

	seenTables := make(map[string]bool, len(req.Sources))
	summaries := make([]AnalyticsSourceSummary, 0, len(req.Sources))
	for i, src := range req.Sources {
		abs, info, err := validateAnalyticsFilePath(src.Path)
		if err != nil {
			return FileAnalyticsResult{}, err
		}
		fmtName, err := detectAnalyticsFormat(abs, src.Format)
		if err != nil {
			return FileAnalyticsResult{}, err
		}
		table := strings.TrimSpace(src.Table)
		if table == "" {
			table = sanitizeAnalyticsIdent(strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)), fmt.Sprintf("t%d", i+1))
		}
		if !validAnalyticsTableRe.MatchString(table) {
			return FileAnalyticsResult{}, fmt.Errorf("invalid table alias %q", table)
		}
		lowTable := strings.ToLower(table)
		if seenTables[lowTable] {
			return FileAnalyticsResult{}, fmt.Errorf("duplicate table alias %q", table)
		}
		seenTables[lowTable] = true

		var (
			cols      []string
			rows      [][]any
			truncated bool
		)
		if fmtName == "csv" {
			cols, rows, truncated, err = parseCSVSource(abs, maxAnalyticsRows)
		} else {
			fmtName, cols, rows, truncated, err = parseJSONLSource(abs, fmtName, maxAnalyticsRows)
		}
		if err != nil {
			return FileAnalyticsResult{}, err
		}
		if err := loadTableIntoSQLite(ctx, mem, table, cols, rows); err != nil {
			return FileAnalyticsResult{}, err
		}
		summaries = append(summaries, AnalyticsSourceSummary{
			Table:     table,
			Path:      abs,
			Format:    fmtName,
			SizeBytes: info.Size(),
			RowCount:  len(rows),
			Columns:   cols,
			Truncated: truncated,
		})
	}

	// Enforce read-only execution after staging temp tables.
	if _, err := mem.ExecContext(ctx, `PRAGMA query_only = ON`); err != nil {
		return FileAnalyticsResult{}, err
	}
	qRows, err := mem.QueryContext(ctx, sqlText)
	if err != nil {
		return FileAnalyticsResult{}, fmt.Errorf("analytics query failed: %s", store.Redact(err.Error()))
	}
	defer func() { _ = qRows.Close() }()

	outCols, err := qRows.Columns()
	if err != nil {
		return FileAnalyticsResult{}, err
	}
	resultRows := make([][]any, 0)
	truncated := false
	for qRows.Next() {
		if len(resultRows) >= maxRows {
			truncated = true
			break
		}
		vals := make([]any, len(outCols))
		ptrs := make([]any, len(outCols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := qRows.Scan(ptrs...); err != nil {
			return FileAnalyticsResult{}, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		resultRows = append(resultRows, vals)
	}
	if err := qRows.Err(); err != nil {
		return FileAnalyticsResult{}, fmt.Errorf("analytics scan failed: %s", store.Redact(err.Error()))
	}
	return FileAnalyticsResult{
		Columns:    outCols,
		Rows:       resultRows,
		RowCount:   len(resultRows),
		Truncated:  truncated,
		DurationMs: time.Since(start).Milliseconds(),
		Sources:    summaries,
	}, nil
}
