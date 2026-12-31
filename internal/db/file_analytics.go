package db

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Pure-Go SQLite driver (CGO_ENABLED=0).
)

const (
	// MaxAnalyticsFileBytes caps each input file loaded into the in-memory SQLite ingest engine (64 MiB).
	MaxAnalyticsFileBytes = 64 << 20
	// MaxAnalyticsVtabFileBytes caps each input file streamed via zero-copy dev0_file_vtab (1 GiB).
	MaxAnalyticsVtabFileBytes = 1 << 30
	maxAnalyticsSources       = 8
	maxAnalyticsColumns       = 128
	maxAnalyticsRows          = 250000
	maxAnalyticsResult        = 2000
	maxAnalyticsLineBytes     = 4 << 20
	defaultAnalyticsSec       = 10
	maxAnalyticsSec           = 30
)

var validAnalyticsTableRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

func timeDurationSec(sec int) time.Duration {
	return time.Duration(sec) * time.Second
}

// AnalyticsSourceSpec describes a local CSV, JSONL, Redis keyspace JSONL snapshot, or uncompressed Parquet file
// mounted as a temp SQLite table.
type AnalyticsSourceSpec struct {
	Table  string `json:"table"`
	Path   string `json:"path"`
	Format string `json:"format,omitempty"` // auto | csv | jsonl | redis_jsonl | parquet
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
	QueryID    string                `json:"queryId,omitempty"`
	Sources    []AnalyticsSourceSpec `json:"sources"`
	SQL        string                `json:"sql"`
	MaxRows    int                   `json:"maxRows,omitempty"`
	TimeoutSec int                   `json:"timeoutSec,omitempty"`
	Mode       string                `json:"mode,omitempty"` // "" / auto | vtab | ingest
}

// FileAnalyticsResult holds tabular rows, schema summaries, timing, and engine telemetry from an ad-hoc file analytics query.
type FileAnalyticsResult struct {
	Columns     []string                 `json:"columns"`
	Rows        [][]any                  `json:"rows"`
	RowCount    int                      `json:"rowCount"`
	Truncated   bool                     `json:"truncated,omitempty"`
	DurationMs  int64                    `json:"durationMs"`
	EngineMode  string                   `json:"engineMode,omitempty"` // vtab | ingest | spill
	ZeroCopy    bool                     `json:"zeroCopy,omitempty"`
	Spilled     bool                     `json:"spilled,omitempty"`
	RowsScanned int64                    `json:"rowsScanned,omitempty"`
	BytesRead   int64                    `json:"bytesRead,omitempty"`
	Sources     []AnalyticsSourceSummary `json:"sources"`
}

func validateAnalyticsFilePath(raw string) (string, os.FileInfo, error) {
	return validateAnalyticsFilePathWithLimit(raw, MaxAnalyticsFileBytes)
}

func validateAnalyticsVtabFilePath(raw string) (string, os.FileInfo, error) {
	return validateAnalyticsFilePathWithLimit(raw, MaxAnalyticsVtabFileBytes)
}

func validateAnalyticsFilePathWithLimit(raw string, maxBytes int64) (string, os.FileInfo, error) {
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
	if maxBytes > 0 && linfo.Size() > maxBytes {
		return "", nil, fmt.Errorf("analytics file exceeds %d MiB cap", maxBytes>>20)
	}
	return abs, linfo, nil
}

func isDarwinSystemRootSymlink(p string) bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	if p != "/var" && p != "/tmp" && p != "/etc" {
		return false
	}
	target, err := os.Readlink(p)
	if err != nil {
		return false
	}
	return strings.TrimPrefix(filepath.Clean(target), "/") == "private"+p
}

func rejectSymlinkAncestors(abs string) error {
	cleanAbs := filepath.Clean(abs)
	cur := cleanAbs
	for {
		info, err := os.Lstat(cur)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			if cur == cleanAbs || !isDarwinSystemRootSymlink(cur) {
				return fmt.Errorf("symlink component %q is not allowed", cur)
			}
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
	case "csv", "jsonl", "redis_jsonl", "parquet":
		return req, nil
	case "", "auto":
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".csv":
			return "csv", nil
		case ".jsonl", ".ndjson":
			return "jsonl", nil
		case ".parquet":
			return "parquet", nil
		default:
			return "", fmt.Errorf("unable to infer format for %q (specify csv, jsonl, redis_jsonl, or parquet)", filepath.Base(path))
		}
	default:
		return "", fmt.Errorf("unsupported analytics format %q (use auto, csv, jsonl, redis_jsonl, or parquet)", requested)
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

func inspectCSVStream(ctx context.Context, path string, maxRows int) ([]string, int, bool, error) {
	f, err := os.Open(path)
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
	count := 0
	truncated := false
	for {
		if ctx != nil && ctx.Err() != nil {
			return nil, count, truncated, ctx.Err()
		}
		_, rerr := r.Read()
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			return nil, count, truncated, fmt.Errorf("read CSV row %d: %w", count+2, rerr)
		}
		if count >= maxRows {
			truncated = true
			break
		}
		count++
	}
	return cols, count, truncated, nil
}

// InspectAnalyticsFile validates a local CSV/JSONL/Redis-snapshot/Parquet file and reports its inferred schema
// without loading rows into heap memory.
func InspectAnalyticsFile(path, format string) (AnalyticsSourceSummary, error) {
	abs, info, err := validateAnalyticsVtabFilePath(path)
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
		rowCount  int
		truncated bool
	)
	switch fmtName {
	case "csv":
		cols, rowCount, truncated, err = inspectCSVStream(context.Background(), abs, maxAnalyticsRows)
	case "parquet":
		var n64 int64
		cols, n64, err = InspectParquetFile(abs)
		if n64 > int64(maxAnalyticsRows) {
			rowCount = maxAnalyticsRows
			truncated = true
		} else {
			rowCount = int(n64)
		}
	default:
		fmtName, _, cols, rowCount, truncated, err = inspectJSONLSchema(context.Background(), abs, fmtName, maxAnalyticsRows)
	}
	if err != nil {
		return AnalyticsSourceSummary{}, err
	}
	return AnalyticsSourceSummary{
		Table:     table,
		Path:      abs,
		Format:    fmtName,
		SizeBytes: info.Size(),
		RowCount:  rowCount,
		Columns:   cols,
		Truncated: truncated,
	}, nil
}

// RunFileAnalyticsQuery runs a read-only SQL query over validated local CSV/JSONL/Redis-snapshot/Parquet files.
// By default ("", "auto", "vtab") it uses the zero-copy streaming dev0_file_vtab virtual table module.
// Passing Mode: "ingest" selects the bounded batch-ingest/spill SQLite path.
func RunFileAnalyticsQuery(parentCtx context.Context, req FileAnalyticsRequest) (FileAnalyticsResult, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", "auto", "vtab":
		return RunFileAnalyticsVtabQuery(parentCtx, req)
	case "ingest":
		return runFileAnalyticsIngestQuery(parentCtx, req)
	default:
		return FileAnalyticsResult{}, fmt.Errorf("unsupported analytics mode %q (use auto, vtab, or ingest)", req.Mode)
	}
}

func runFileAnalyticsIngestQuery(parentCtx context.Context, req FileAnalyticsRequest) (FileAnalyticsResult, error) {
	maxRows := req.MaxRows
	if maxRows <= 0 || maxRows > maxAnalyticsResult {
		maxRows = maxAnalyticsResult
	}
	start := time.Now()
	var (
		resultRows = make([][]any, 0)
		truncated  bool
	)
	summaries, outCols, spilled, err := runAnalyticsQueryRowsWithSpill(parentCtx, req, AnalyticsSpillThresholdBytes, func(_ []string, row []any) error {
		if len(resultRows) >= maxRows {
			truncated = true
			return errAnalyticsStop
		}
		resultRows = append(resultRows, row)
		return nil
	})
	if err != nil {
		return FileAnalyticsResult{}, err
	}
	if outCols == nil {
		outCols = []string{}
	}
	var rowsScanned, bytesRead int64
	for _, s := range summaries {
		rowsScanned += int64(s.RowCount)
		bytesRead += s.SizeBytes
	}
	engineMode := "ingest"
	if spilled {
		engineMode = "spill"
	}
	return FileAnalyticsResult{
		Columns:     outCols,
		Rows:        resultRows,
		RowCount:    len(resultRows),
		Truncated:   truncated,
		DurationMs:  time.Since(start).Milliseconds(),
		EngineMode:  engineMode,
		ZeroCopy:    false,
		Spilled:     spilled,
		RowsScanned: rowsScanned,
		BytesRead:   bytesRead,
		Sources:     summaries,
	}, nil
}
