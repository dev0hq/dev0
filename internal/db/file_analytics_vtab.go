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
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/store"
	_ "modernc.org/sqlite" // Pure-Go SQLite driver (CGO_ENABLED=0).
	"modernc.org/sqlite/vtab"
)

// FileAnalyticsVtabModuleName is the default SQLite virtual table module name for zero-copy file queries.
const FileAnalyticsVtabModuleName = "dev0_file_vtab"

var (
	vtabRegMu   sync.Mutex
	vtabRegDone = make(map[string]bool)
)

// RegisterFileAnalyticsVtab registers the pure-Go streaming CSV/NDJSON/Parquet virtual table module
// on db under moduleName (defaults to FileAnalyticsVtabModuleName).
// Safe to call multiple times: modernc.org/sqlite registers modules at the driver level, so duplicate
// registration for the same module name is treated as an idempotent no-op.
func RegisterFileAnalyticsVtab(db *sql.DB, moduleName string) error {
	name := strings.TrimSpace(moduleName)
	if name == "" {
		name = FileAnalyticsVtabModuleName
	}
	if !validAnalyticsTableRe.MatchString(name) {
		return fmt.Errorf("invalid virtual table module name %q", name)
	}
	vtabRegMu.Lock()
	defer vtabRegMu.Unlock()
	if vtabRegDone[name] {
		return nil
	}
	if err := vtab.RegisterModule(db, name, &fileAnalyticsVtabModule{}); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "already registered") {
			vtabRegDone[name] = true
			return nil
		}
		return err
	}
	vtabRegDone[name] = true
	return nil
}

type fileAnalyticsVtabModule struct{}

func (m *fileAnalyticsVtabModule) Create(ctx vtab.Context, args []string) (vtab.Table, error) {
	return m.Connect(ctx, args)
}

func (m *fileAnalyticsVtabModule) Connect(ctx vtab.Context, args []string) (vtab.Table, error) {
	if len(args) < 4 {
		return nil, fmt.Errorf("%s requires a file path argument", FileAnalyticsVtabModuleName)
	}
	rawPath := unquoteVtabArg(args[3])
	rawFormat := ""
	if len(args) >= 5 {
		rawFormat = unquoteVtabArg(args[4])
	}
	trackerToken := ""
	if len(args) >= 6 {
		trackerToken = unquoteVtabArg(args[5])
	}
	tableAlias := ""
	if len(args) >= 7 {
		tableAlias = unquoteVtabArg(args[6])
	}
	tracker := lookupVtabTracker(trackerToken)
	abs, info, err := validateAnalyticsVtabFilePath(rawPath)
	if err != nil {
		return nil, err
	}
	fmtName, err := detectAnalyticsFormat(abs, rawFormat)
	if err != nil {
		return nil, err
	}
	var scanCtx context.Context
	if tracker != nil {
		scanCtx = tracker.ctx
	}
	var (
		cols     []string
		rawCols  []string
		detected = fmtName
		estRows  int64
	)
	switch fmtName {
	case "csv":
		cols, err = inspectCSVHeaderOnly(abs)
		estRows = 1000
	case "parquet":
		cols, estRows, err = InspectParquetFile(abs)
	default:
		detected, rawCols, cols, estRows, err = sampleJSONLSchemaForVtab(scanCtx, abs, fmtName, info.Size())
	}
	if err != nil {
		return nil, err
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("virtual table source %q has no columns", filepath.Base(abs))
	}

	colDefs := make([]string, len(cols))
	for i, c := range cols {
		colDefs[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
	}
	if err := ctx.Declare(fmt.Sprintf(`CREATE TABLE x (%s)`, strings.Join(colDefs, ", "))); err != nil {
		return nil, fmt.Errorf("declare virtual table schema: %w", err)
	}
	var srcStats *vtabSourceStats
	if tracker != nil {
		key := tableAlias
		if key == "" {
			key = abs
		}
		srcStats = tracker.ensureSource(key)
		srcStats.setMeta(detected, cols, estRows)
	}
	return &fileAnalyticsVtabTable{
		path:     abs,
		format:   detected,
		cols:     cols,
		rawCols:  rawCols,
		estRows:  estRows,
		tracker:  tracker,
		srcStats: srcStats,
	}, nil
}

func unquoteVtabArg(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && s[0] == '\'' && s[len(s)-1] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return strings.ReplaceAll(s[1:len(s)-1], `""`, `"`)
	}
	return s
}

func escapeSQLiteStringLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func inspectCSVHeaderOnly(path string) ([]string, error) {
	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsFilePath
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	r := csv.NewReader(bufio.NewReaderSize(f, 16<<10))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("CSV file is empty")
	}
	if err != nil {
		return nil, fmt.Errorf("read CSV header: %w", err)
	}
	if len(header) > maxAnalyticsColumns {
		header = header[:maxAnalyticsColumns]
	}
	return dedupeAnalyticsColumns(header), nil
}

type fileAnalyticsVtabTable struct {
	path     string
	format   string
	cols     []string
	rawCols  []string
	estRows  int64
	tracker  *vtabQueryTracker
	srcStats *vtabSourceStats
}

func (t *fileAnalyticsVtabTable) BestIndex(info *vtab.IndexInfo) error {
	rows := t.estRows
	if rows <= 0 {
		rows = 1000
	}
	info.IdxNum = 0
	info.EstimatedRows = rows
	info.EstimatedCost = float64(rows)
	return nil
}

func (t *fileAnalyticsVtabTable) Open() (vtab.Cursor, error) {
	return &fileAnalyticsVtabCursor{table: t}, nil
}

func (t *fileAnalyticsVtabTable) Disconnect() error { return nil }
func (t *fileAnalyticsVtabTable) Destroy() error    { return nil }

type fileAnalyticsVtabCursor struct {
	table  *fileAnalyticsVtabTable
	file   *os.File
	eof    bool
	rowid  int64
	curRow []vtab.Value

	// CSV streaming state
	csvReader *csv.Reader

	// JSONL / NDJSON streaming state
	scanner *bufio.Scanner

	// Parquet lazy row-group streaming state
	pqMeta   *pqFileMeta
	pqLeaves []pqSchemaElem
	pqFileSz int64
	pqRGIdx  int
	pqRowIdx int
	pqRGCols [][]any
	pqRGRows int
}

func (c *fileAnalyticsVtabCursor) Filter(_ int, _ string, _ []vtab.Value) error {
	_ = c.Close()
	c.eof = false
	c.rowid = 0
	c.curRow = make([]vtab.Value, len(c.table.cols))

	var byteCounter *atomic.Int64
	if c.table.tracker != nil {
		byteCounter = &c.table.tracker.bytesRead
	}
	switch c.table.format {
	case "csv":
		f, err := os.Open(c.table.path) //nolint:gosec // G304: validated by Connect
		if err != nil {
			c.eof = true
			return err
		}
		c.file = f
		var src io.Reader = f
		if byteCounter != nil {
			src = &countingReader{r: f, counter: byteCounter}
		}
		r := csv.NewReader(bufio.NewReaderSize(src, 64<<10))
		r.FieldsPerRecord = -1
		r.LazyQuotes = true
		if _, err := r.Read(); err != nil {
			_ = c.Close()
			if errors.Is(err, io.EOF) {
				c.eof = true
				return nil
			}
			return fmt.Errorf("read CSV header: %w", err)
		}
		c.csvReader = r
	case "parquet":
		f, fm, leaves, fileSz, err := openParquetMeta(c.table.path)
		if err != nil {
			c.eof = true
			return err
		}
		c.file = f
		c.pqMeta = &fm
		c.pqLeaves = leaves
		c.pqFileSz = fileSz
		c.pqRGIdx = 0
		c.pqRowIdx = 0
		c.pqRGCols = nil
		c.pqRGRows = 0
	default:
		f, err := os.Open(c.table.path) //nolint:gosec // G304: validated by Connect
		if err != nil {
			c.eof = true
			return err
		}
		c.file = f
		var src io.Reader = f
		if byteCounter != nil {
			src = &countingReader{r: f, counter: byteCounter}
		}
		sc := bufio.NewScanner(src)
		sc.Buffer(make([]byte, 64<<10), maxAnalyticsLineBytes)
		c.scanner = sc
	}
	return c.Next()
}

func (c *fileAnalyticsVtabCursor) Next() error {
	if c.eof {
		return nil
	}
	if c.table.tracker != nil && c.table.tracker.ctx != nil {
		if err := c.table.tracker.ctx.Err(); err != nil {
			c.eof = true
			_ = c.Close()
			return err
		}
	}
	if c.rowid >= maxVtabScanRows {
		c.eof = true
		c.table.srcStats.setTruncated()
		_ = c.Close()
		return nil
	}
	var err error
	switch c.table.format {
	case "csv":
		err = c.nextCSV()
	case "parquet":
		err = c.nextParquet()
	default:
		err = c.nextJSONL()
	}
	if err == nil && !c.eof {
		if c.table.tracker != nil {
			c.table.tracker.rowsScanned.Add(1)
		}
		c.table.srcStats.recordRow(c.rowid)
	}
	return err
}

func (c *fileAnalyticsVtabCursor) nextCSV() error {
	if c.csvReader == nil {
		c.eof = true
		return nil
	}
	rec, err := c.csvReader.Read()
	if errors.Is(err, io.EOF) {
		c.eof = true
		return c.Close()
	}
	if err != nil {
		_ = c.Close()
		return fmt.Errorf("read CSV row %d: %w", c.rowid+2, err)
	}
	clear(c.curRow)
	for i := range c.table.cols {
		if i < len(rec) {
			c.curRow[i] = rec[i]
		}
	}
	c.rowid++
	return nil
}

func (c *fileAnalyticsVtabCursor) nextJSONL() error {
	if c.scanner == nil {
		c.eof = true
		return nil
	}
	for c.scanner.Scan() {
		if c.table.tracker != nil && c.table.tracker.ctx != nil {
			if err := c.table.tracker.ctx.Err(); err != nil {
				c.eof = true
				_ = c.Close()
				return err
			}
		}
		line := strings.TrimSpace(c.scanner.Text())
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			_ = c.Close()
			return fmt.Errorf("invalid JSONL record on row %d: %w", c.rowid+1, err)
		}
		clear(c.curRow)
		if c.table.format == "redis_jsonl" {
			vals := []any{
				jsonCellValue(obj["key"]),
				jsonCellValue(obj["type"]),
				jsonCellValue(obj["ttlMs"]),
				jsonCellValue(obj["sizeBytes"]),
				jsonCellValue(obj["valuePreview"]),
				jsonCellValue(obj["valueHash"]),
				jsonCellValue(obj["redacted"]),
				jsonCellValue(obj["shard"]),
			}
			for i := 0; i < len(c.curRow) && i < len(vals); i++ {
				c.curRow[i] = toVtabValue(vals[i])
			}
		} else {
			for i, rk := range c.table.rawCols {
				if i < len(c.curRow) {
					c.curRow[i] = toVtabValue(jsonCellValue(obj[rk]))
				}
			}
		}
		c.rowid++
		return nil
	}
	if err := c.scanner.Err(); err != nil {
		_ = c.Close()
		return fmt.Errorf("read JSONL stream: %w", err)
	}
	c.eof = true
	return c.Close()
}

func (c *fileAnalyticsVtabCursor) nextParquet() error {
	if c.file == nil || c.pqMeta == nil {
		c.eof = true
		return nil
	}
	for c.pqRowIdx >= c.pqRGRows {
		// Release previous row group memory before loading the next one.
		c.pqRGCols = nil
		c.pqRGRows = 0
		c.pqRowIdx = 0
		if c.pqRGIdx >= len(c.pqMeta.rowGroups) {
			c.eof = true
			return c.Close()
		}
		rg := c.pqMeta.rowGroups[c.pqRGIdx]
		c.pqRGIdx++
		if len(rg.columns) != len(c.pqLeaves) {
			_ = c.Close()
			return fmt.Errorf("parquet row group column count mismatch (%d vs %d)", len(rg.columns), len(c.pqLeaves))
		}
		if rg.numRows < 0 || rg.numRows > maxVtabScanRows {
			_ = c.Close()
			return fmt.Errorf("invalid parquet row group row count (%d)", rg.numRows)
		}
		want := int(rg.numRows)
		remaining := maxVtabScanRows - int(c.rowid)
		if remaining <= 0 {
			c.eof = true
			c.table.srcStats.setTruncated()
			return c.Close()
		}
		if want > remaining {
			want = remaining
		}
		if want == 0 {
			continue
		}
		colVals := make([][]any, len(c.pqLeaves))
		for ci := range c.pqLeaves {
			if c.table.tracker != nil && c.table.tracker.ctx != nil {
				if err := c.table.tracker.ctx.Err(); err != nil {
					c.eof = true
					_ = c.Close()
					return err
				}
			}
			vals, err := readColumnChunkValues(c.file, c.pqFileSz, rg.columns[ci], c.pqLeaves[ci], want)
			if err != nil {
				_ = c.Close()
				return fmt.Errorf("parquet column %q: %w", c.pqLeaves[ci].name, err)
			}
			if c.table.tracker != nil && rg.columns[ci].meta.totalCompressedSz > 0 {
				c.table.tracker.bytesRead.Add(rg.columns[ci].meta.totalCompressedSz)
			}
			colVals[ci] = vals
		}
		c.pqRGCols = colVals
		c.pqRGRows = want
	}
	clear(c.curRow)
	for ci := range c.table.cols {
		if ci < len(c.pqRGCols) && c.pqRowIdx < len(c.pqRGCols[ci]) {
			c.curRow[ci] = toVtabValue(c.pqRGCols[ci][c.pqRowIdx])
		}
	}
	c.pqRowIdx++
	c.rowid++
	return nil
}

func toVtabValue(v any) vtab.Value {
	switch tv := v.(type) {
	case nil:
		return nil
	case bool:
		if tv {
			return int64(1)
		}
		return int64(0)
	case int:
		return int64(tv)
	case int32:
		return int64(tv)
	case int64:
		return tv
	case float32:
		return float64(tv)
	case float64:
		return tv
	case string:
		return tv
	case []byte:
		out := make([]byte, len(tv))
		copy(out, tv)
		return out
	default:
		return fmt.Sprint(tv)
	}
}

func (c *fileAnalyticsVtabCursor) Eof() bool { return c.eof }

func (c *fileAnalyticsVtabCursor) Column(col int) (vtab.Value, error) {
	if c.eof {
		return nil, nil
	}
	if col < 0 || col >= len(c.curRow) {
		return nil, fmt.Errorf("virtual table column index %d out of range", col)
	}
	return c.curRow[col], nil
}

func (c *fileAnalyticsVtabCursor) Rowid() (int64, error) {
	return c.rowid, nil
}

func (c *fileAnalyticsVtabCursor) Close() error {
	var err error
	if c.file != nil {
		err = c.file.Close()
		c.file = nil
	}
	c.csvReader = nil
	c.scanner = nil
	c.pqMeta = nil
	c.pqLeaves = nil
	c.pqRGCols = nil
	c.pqRGRows = 0
	c.pqRowIdx = 0
	c.curRow = nil
	c.eof = true
	return err
}

// RunFileAnalyticsVtabQuery executes a read-only SQL query over CSV/NDJSON/Parquet sources
// using the zero-copy streaming virtual table module (no full pre-ingestion into RAM).
func RunFileAnalyticsVtabQuery(parentCtx context.Context, req FileAnalyticsRequest) (FileAnalyticsResult, error) {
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
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > maxAnalyticsResult {
		maxRows = maxAnalyticsResult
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

	start := time.Now()
	tracker := newVtabQueryTracker(ctx)
	defer tracker.release()

	mem, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return FileAnalyticsResult{}, fmt.Errorf("open virtual table analytics engine: %w", err)
	}
	mem.SetMaxOpenConns(1)
	defer func() { _ = mem.Close() }()

	if err := RegisterFileAnalyticsVtab(mem, FileAnalyticsVtabModuleName); err != nil {
		return FileAnalyticsResult{}, fmt.Errorf("register virtual table module: %w", err)
	}

	seen := make(map[string]bool, len(req.Sources))
	summaries := make([]AnalyticsSourceSummary, 0, len(req.Sources))
	for i, src := range req.Sources {
		if err := ctx.Err(); err != nil {
			return FileAnalyticsResult{}, err
		}
		abs, info, err := validateAnalyticsVtabFilePath(src.Path)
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
		low := strings.ToLower(table)
		if seen[low] {
			return FileAnalyticsResult{}, fmt.Errorf("duplicate table alias %q", table)
		}
		seen[low] = true

		createSQL := fmt.Sprintf(
			`CREATE VIRTUAL TABLE "%s" USING %s(%s, %s, %s, %s)`,
			table,
			FileAnalyticsVtabModuleName,
			escapeSQLiteStringLiteral(abs),
			escapeSQLiteStringLiteral(fmtName),
			escapeSQLiteStringLiteral(tracker.token),
			escapeSQLiteStringLiteral(table),
		)
		if _, err := mem.ExecContext(ctx, createSQL); err != nil {
			if ctx.Err() != nil {
				return FileAnalyticsResult{}, ctx.Err()
			}
			return FileAnalyticsResult{}, fmt.Errorf("mount virtual table %q: %w", table, err)
		}
		stFormat, stCols, _, _ := tracker.getSource(table).snapshot(fmtName == "parquet")
		if stFormat == "" {
			stFormat = fmtName
		}
		summaries = append(summaries, AnalyticsSourceSummary{
			Table:     table,
			Path:      abs,
			Format:    stFormat,
			SizeBytes: info.Size(),
			Columns:   stCols,
		})
	}

	if _, err := mem.ExecContext(ctx, `PRAGMA query_only = ON`); err != nil {
		return FileAnalyticsResult{}, err
	}
	rows, err := mem.QueryContext(ctx, sqlText)
	if err != nil {
		if ctx.Err() != nil {
			return FileAnalyticsResult{}, ctx.Err()
		}
		return FileAnalyticsResult{}, fmt.Errorf("vtab analytics query failed: %s", store.Redact(err.Error()))
	}
	defer func() { _ = rows.Close() }()

	outCols, err := rows.Columns()
	if err != nil {
		return FileAnalyticsResult{}, err
	}
	resultRows := make([][]any, 0)
	truncated := false
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return FileAnalyticsResult{}, err
		}
		if len(resultRows) >= maxRows {
			truncated = true
			break
		}
		vals := make([]any, len(outCols))
		ptrs := make([]any, len(outCols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return FileAnalyticsResult{}, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		resultRows = append(resultRows, vals)
	}
	if err := rows.Err(); err != nil {
		if ctx.Err() != nil {
			return FileAnalyticsResult{}, ctx.Err()
		}
		return FileAnalyticsResult{}, fmt.Errorf("vtab analytics scan failed: %s", store.Redact(err.Error()))
	}
	for i := range summaries {
		if st := tracker.getSource(summaries[i].Table); st != nil {
			sf, sc, rc, tr := st.snapshot(summaries[i].Format == "parquet")
			if sf != "" {
				summaries[i].Format = sf
			}
			if len(sc) > 0 {
				summaries[i].Columns = sc
			}
			summaries[i].RowCount = rc
			summaries[i].Truncated = tr
		}
	}
	if outCols == nil {
		outCols = []string{}
	}
	return FileAnalyticsResult{
		Columns:     outCols,
		Rows:        resultRows,
		RowCount:    len(resultRows),
		Truncated:   truncated,
		DurationMs:  time.Since(start).Milliseconds(),
		EngineMode:  "vtab",
		ZeroCopy:    true,
		Spilled:     false,
		RowsScanned: tracker.rowsScanned.Load(),
		BytesRead:   tracker.bytesRead.Load(),
		Sources:     summaries,
	}, nil
}
