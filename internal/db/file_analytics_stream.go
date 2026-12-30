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
	"sort"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const analyticsBatchSize = 1000

var redisSnapshotCols = []string{"key", "type", "ttl_ms", "size_bytes", "value_preview", "value_hash", "redacted", "shard"}

func createAnalyticsTable(ctx context.Context, conn *sql.DB, table string, cols []string) (string, error) {
	if !validAnalyticsTableRe.MatchString(table) {
		return "", fmt.Errorf("invalid table identifier %q (use letters, digits, underscores)", table)
	}
	if len(cols) == 0 {
		return "", fmt.Errorf("source %q has no columns", table)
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
		return "", fmt.Errorf("create temp table %q: %w", table, err)
	}
	return fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, table, strings.Join(colNames, ", "), strings.Join(placeholders, ", ")), nil
}

func insertAnalyticsBatch(ctx context.Context, conn *sql.DB, insertSQL string, batch [][]any) error {
	if len(batch) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, insertSQL)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, r := range batch {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := stmt.ExecContext(ctx, r...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// streamCSVToSQLite streams a CSV file into SQLite in bounded batches (constant RAM).
func streamCSVToSQLite(ctx context.Context, conn *sql.DB, table, path string, maxRows int) ([]string, int, bool, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsFilePath
	if err != nil {
		return nil, 0, false, err
	}
	defer func() { _ = f.Close() }()

	r := csv.NewReader(bufio.NewReaderSize(f, 64<<10))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, 0, false, fmt.Errorf("CSV file is empty")
	}
	if err != nil {
		return nil, 0, false, fmt.Errorf("read CSV header: %w", err)
	}
	if len(header) > maxAnalyticsColumns {
		header = header[:maxAnalyticsColumns]
	}
	cols := dedupeAnalyticsColumns(header)
	insertSQL, err := createAnalyticsTable(ctx, conn, table, cols)
	if err != nil {
		return nil, 0, false, err
	}

	batch := make([][]any, 0, analyticsBatchSize)
	total := 0
	truncated := false
	for {
		if err := ctx.Err(); err != nil {
			return nil, total, truncated, err
		}
		rec, rerr := r.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, total, truncated, fmt.Errorf("read CSV row %d: %w", total+2, rerr)
		}
		if total >= maxRows {
			truncated = true
			break
		}
		row := make([]any, len(cols))
		for i := range cols {
			if i < len(rec) {
				row[i] = rec[i]
			}
		}
		batch = append(batch, row)
		total++
		if len(batch) >= analyticsBatchSize {
			if err := insertAnalyticsBatch(ctx, conn, insertSQL, batch); err != nil {
				return nil, total, truncated, err
			}
			batch = batch[:0]
		}
	}
	if err := insertAnalyticsBatch(ctx, conn, insertSQL, batch); err != nil {
		return nil, total, truncated, err
	}
	return cols, total, truncated, nil
}

// inspectJSONLSchema scans keys in streaming fashion without retaining row values in memory.
func inspectJSONLSchema(ctx context.Context, path, mode string, maxRows int) (string, []string, []string, int, bool, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsFilePath
	if err != nil {
		return "", nil, nil, 0, false, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), maxAnalyticsLineBytes)

	keySet := make(map[string]bool)
	count := 0
	truncated := false
	detected := mode
	for scanner.Scan() {
		if ctx != nil && ctx.Err() != nil {
			return "", nil, nil, count, truncated, ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return "", nil, nil, count, truncated, fmt.Errorf("invalid JSONL record on line %d: %w", count+1, err)
		}
		if count == 0 && mode == "jsonl" && isRedisSnapshotHeader(obj) {
			detected = "redis_jsonl"
		}
		if count >= maxRows {
			truncated = true
			break
		}
		if detected != "redis_jsonl" {
			for k := range obj {
				if len(keySet) < maxAnalyticsColumns || keySet[k] {
					keySet[k] = true
				}
			}
		}
		count++
	}
	if err := scanner.Err(); err != nil {
		return "", nil, nil, count, truncated, fmt.Errorf("read JSONL file: %w", err)
	}
	if detected == "redis_jsonl" {
		return detected, redisSnapshotCols, redisSnapshotCols, count, truncated, nil
	}
	rawCols := make([]string, 0, len(keySet))
	for k := range keySet {
		rawCols = append(rawCols, k)
	}
	sort.Strings(rawCols)
	if len(rawCols) > maxAnalyticsColumns {
		rawCols = rawCols[:maxAnalyticsColumns]
	}
	return detected, rawCols, dedupeAnalyticsColumns(rawCols), count, truncated, nil
}

// streamJSONLToSQLite streams JSONL / Redis snapshot JSONL rows into SQLite in bounded batches.
func streamJSONLToSQLite(ctx context.Context, conn *sql.DB, table, path, mode string, maxRows int) (string, []string, int, bool, error) {
	detected, rawCols, cols, _, truncated, err := inspectJSONLSchema(ctx, path, mode, maxRows)
	if err != nil {
		return "", nil, 0, false, err
	}
	insertSQL, err := createAnalyticsTable(ctx, conn, table, cols)
	if err != nil {
		return "", nil, 0, false, err
	}

	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsFilePath
	if err != nil {
		return "", nil, 0, false, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), maxAnalyticsLineBytes)

	batch := make([][]any, 0, analyticsBatchSize)
	total := 0
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return "", nil, total, truncated, err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if total >= maxRows {
			truncated = true
			break
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return "", nil, total, truncated, fmt.Errorf("invalid JSONL record on line %d: %w", total+1, err)
		}
		var row []any
		if detected == "redis_jsonl" {
			row = []any{
				jsonCellValue(obj["key"]),
				jsonCellValue(obj["type"]),
				jsonCellValue(obj["ttlMs"]),
				jsonCellValue(obj["sizeBytes"]),
				jsonCellValue(obj["valuePreview"]),
				jsonCellValue(obj["valueHash"]),
				jsonCellValue(obj["redacted"]),
				jsonCellValue(obj["shard"]),
			}
		} else {
			row = make([]any, len(cols))
			for i, rk := range rawCols {
				row[i] = jsonCellValue(obj[rk])
			}
		}
		batch = append(batch, row)
		total++
		if len(batch) >= analyticsBatchSize {
			if err := insertAnalyticsBatch(ctx, conn, insertSQL, batch); err != nil {
				return "", nil, total, truncated, err
			}
			batch = batch[:0]
		}
	}
	if err := scanner.Err(); err != nil {
		return "", nil, total, truncated, fmt.Errorf("read JSONL file: %w", err)
	}
	if err := insertAnalyticsBatch(ctx, conn, insertSQL, batch); err != nil {
		return "", nil, total, truncated, err
	}
	return detected, cols, total, truncated, nil
}

// streamParquetToSQLite streams Parquet row groups into SQLite in bounded batches.
func streamParquetToSQLite(ctx context.Context, conn *sql.DB, table, path string, maxRows int) ([]string, int, bool, error) {
	var (
		cols      []string
		insertSQL string
		created   bool
	)
	total, truncated, err := StreamParquetRows(ctx, path, maxRows, func(c []string, batch [][]any) error {
		if !created {
			cols = c
			var cerr error
			insertSQL, cerr = createAnalyticsTable(ctx, conn, table, cols)
			if cerr != nil {
				return cerr
			}
			created = true
		}
		for i := 0; i < len(batch); i += analyticsBatchSize {
			end := min(i+analyticsBatchSize, len(batch))
			if err := insertAnalyticsBatch(ctx, conn, insertSQL, batch[i:end]); err != nil {
				return err
			}
		}
		return nil
	})
	return cols, total, truncated, err
}

func runAnalyticsQueryRows(parentCtx context.Context, req FileAnalyticsRequest, onRow func(cols []string, row []any) error) ([]AnalyticsSourceSummary, []string, error) {
	return runAnalyticsQueryRowsWithThreshold(parentCtx, req, AnalyticsSpillThresholdBytes, onRow)
}

func runAnalyticsQueryRowsWithThreshold(parentCtx context.Context, req FileAnalyticsRequest, spillThreshold int64, onRow func(cols []string, row []any) error) ([]AnalyticsSourceSummary, []string, error) {
	summaries, outCols, _, err := runAnalyticsQueryRowsWithSpill(parentCtx, req, spillThreshold, onRow)
	return summaries, outCols, err
}

func runAnalyticsQueryRowsWithSpill(parentCtx context.Context, req FileAnalyticsRequest, spillThreshold int64, onRow func(cols []string, row []any) error) ([]AnalyticsSourceSummary, []string, bool, error) {
	if len(req.Sources) == 0 {
		return nil, nil, false, fmt.Errorf("at least one analytics source file is required")
	}
	if len(req.Sources) > maxAnalyticsSources {
		return nil, nil, false, fmt.Errorf("at most %d analytics sources are allowed per query", maxAnalyticsSources)
	}
	sqlText := strings.TrimSpace(req.SQL)
	if sqlText == "" {
		return nil, nil, false, fmt.Errorf("SQL query is required")
	}
	if err := ValidateQuery(sqlText, true, true); err != nil {
		return nil, nil, false, err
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
	ctx, cancel := context.WithTimeout(parentCtx, timeDurationSec(sec))
	defer cancel()

	totalBytes, err := SumAnalyticsSourceBytes(req.Sources)
	if err != nil {
		return nil, nil, false, err
	}
	spillHandle, err := OpenAnalyticsSpillDB(totalBytes, spillThreshold)
	if err != nil {
		return nil, nil, false, err
	}
	defer func() { _ = spillHandle.Close() }()
	spilled := spillHandle.Spilled
	mem := spillHandle.DB

	seenTables := make(map[string]bool, len(req.Sources))
	summaries := make([]AnalyticsSourceSummary, 0, len(req.Sources))
	for i, src := range req.Sources {
		if err := ctx.Err(); err != nil {
			return nil, nil, spilled, err
		}
		abs, info, err := validateAnalyticsFilePath(src.Path)
		if err != nil {
			return nil, nil, spilled, err
		}
		fmtName, err := detectAnalyticsFormat(abs, src.Format)
		if err != nil {
			return nil, nil, spilled, err
		}
		table := strings.TrimSpace(src.Table)
		if table == "" {
			table = sanitizeAnalyticsIdent(strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)), fmt.Sprintf("t%d", i+1))
		}
		if !validAnalyticsTableRe.MatchString(table) {
			return nil, nil, spilled, fmt.Errorf("invalid table alias %q", table)
		}
		lowTable := strings.ToLower(table)
		if seenTables[lowTable] {
			return nil, nil, spilled, fmt.Errorf("duplicate table alias %q", table)
		}
		seenTables[lowTable] = true

		var (
			cols      []string
			rowCount  int
			truncated bool
		)
		switch fmtName {
		case "csv":
			cols, rowCount, truncated, err = streamCSVToSQLite(ctx, mem, table, abs, maxAnalyticsRows)
		case "parquet":
			cols, rowCount, truncated, err = streamParquetToSQLite(ctx, mem, table, abs, maxAnalyticsRows)
		default:
			fmtName, cols, rowCount, truncated, err = streamJSONLToSQLite(ctx, mem, table, abs, fmtName, maxAnalyticsRows)
		}
		if err != nil {
			return nil, nil, spilled, err
		}
		summaries = append(summaries, AnalyticsSourceSummary{
			Table:     table,
			Path:      abs,
			Format:    fmtName,
			SizeBytes: info.Size(),
			RowCount:  rowCount,
			Columns:   cols,
			Truncated: truncated,
		})
	}

	if _, err := mem.ExecContext(ctx, `PRAGMA query_only = ON`); err != nil {
		return nil, nil, spilled, err
	}
	qRows, err := mem.QueryContext(ctx, sqlText)
	if err != nil {
		return nil, nil, spilled, fmt.Errorf("analytics query failed: %s", store.Redact(err.Error()))
	}
	defer func() { _ = qRows.Close() }()

	outCols, err := qRows.Columns()
	if err != nil {
		return nil, nil, spilled, err
	}
	for qRows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, outCols, spilled, err
		}
		vals := make([]any, len(outCols))
		ptrs := make([]any, len(outCols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := qRows.Scan(ptrs...); err != nil {
			return nil, outCols, spilled, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		if err := onRow(outCols, vals); err != nil {
			if errors.Is(err, errAnalyticsStop) {
				return summaries, outCols, spilled, nil
			}
			return nil, outCols, spilled, err
		}
	}
	if err := qRows.Err(); err != nil {
		return nil, outCols, spilled, fmt.Errorf("analytics scan failed: %s", store.Redact(err.Error()))
	}
	return summaries, outCols, spilled, nil
}

var errAnalyticsStop = errors.New("analytics stream stop")

// StreamFileAnalyticsNDJSON streams query results directly as NDJSON to w without buffering the full result set.
func StreamFileAnalyticsNDJSON(parentCtx context.Context, req FileAnalyticsRequest, w io.Writer) (int, error) {
	bw := bufio.NewWriterSize(w, 64<<10)
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > maxAnalyticsRows {
		maxRows = maxAnalyticsRows
	}
	count := 0
	enc := json.NewEncoder(bw)
	_, _, err := runAnalyticsQueryRows(parentCtx, req, func(cols []string, row []any) error {
		if count >= maxRows {
			return errAnalyticsStop
		}
		obj := make(map[string]any, len(cols))
		for i, c := range cols {
			obj[c] = row[i]
		}
		if err := enc.Encode(obj); err != nil {
			return err
		}
		count++
		return nil
	})
	if err != nil {
		return count, err
	}
	if err := bw.Flush(); err != nil {
		return count, err
	}
	return count, nil
}

type cappedExportWriter struct {
	w       io.Writer
	written int64
	limit   int64
}

func (c *cappedExportWriter) Write(p []byte) (int, error) {
	if c.written+int64(len(p)) > c.limit {
		return 0, fmt.Errorf("NDJSON export exceeds %d MiB cap", c.limit>>20)
	}
	n, err := c.w.Write(p)
	c.written += int64(n)
	return n, err
}

// ExportFileAnalyticsNDJSON streams query results directly to a temp file and renames atomically
// to outPath as NDJSON with 0600 permissions (no full-result bytes.Buffer accumulation).
func ExportFileAnalyticsNDJSON(parentCtx context.Context, req FileAnalyticsRequest, outPath string) (string, int, error) {
	clean, err := validateAnalyticsOutputPath(outPath)
	if err != nil {
		return "", 0, err
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	tmp, err := os.CreateTemp(dir, "analytics-*.ndjson.tmp")
	if err != nil {
		return "", 0, err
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
		return "", 0, err
	}
	cw := &cappedExportWriter{w: tmp, limit: MaxAnalyticsFileBytes}
	count, err := StreamFileAnalyticsNDJSON(parentCtx, req, cw)
	if err != nil {
		_ = tmp.Close()
		return "", count, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", count, err
	}
	if err := tmp.Close(); err != nil {
		return "", count, err
	}
	if err := os.Rename(tmpName, clean); err != nil {
		return "", count, err
	}
	cleanup = false
	return clean, count, nil
}

// ExportFileAnalyticsParquet executes req and writes results atomically to outPath as uncompressed PLAIN Parquet.
func ExportFileAnalyticsParquet(parentCtx context.Context, req FileAnalyticsRequest, outPath string) (string, int, error) {
	clean, err := validateAnalyticsOutputPath(outPath)
	if err != nil {
		return "", 0, err
	}
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > maxAnalyticsRows {
		maxRows = maxAnalyticsRows
	}
	var rows [][]any
	_, cols, err := runAnalyticsQueryRows(parentCtx, req, func(_ []string, row []any) error {
		if len(rows) >= maxRows {
			return errAnalyticsStop
		}
		rows = append(rows, row)
		return nil
	})
	if err != nil {
		return "", 0, err
	}
	if len(cols) == 0 {
		return "", 0, fmt.Errorf("query returned no columns for parquet export")
	}
	if err := WriteParquetFile(clean, cols, rows); err != nil {
		return "", len(rows), err
	}
	return clean, len(rows), nil
}
