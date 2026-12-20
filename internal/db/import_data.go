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
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	maxImportPreviewRows = 10
	maxImportDataBatch   = 250
	maxImportColumns     = 256
)

// ImportPreview shows detected columns and sample rows before importing CSV or JSON data into a table.
type ImportPreview struct {
	Format        string     `json:"format"`
	Columns       []string   `json:"columns"`
	SampleRows    [][]string `json:"sampleRows"`
	TotalEstimate int        `json:"totalEstimate"`
}

// ImportDataRequest configures a streaming CSV or JSON table import.
type ImportDataRequest struct {
	ConnectionID string            `json:"connectionId"`
	Database     string            `json:"database,omitempty"`
	Table        string            `json:"table"`
	FilePath     string            `json:"filePath"`
	Format       string            `json:"format"` // csv | json
	ColumnMap    map[string]string `json:"columnMap,omitempty"`
	HasHeader    bool              `json:"hasHeader"`
	ConfirmProd  bool              `json:"confirmProd"`
}

// ImportDataResult summarizes a completed CSV or JSON table import.
type ImportDataResult struct {
	RowsInserted int   `json:"rowsInserted"`
	DurationMs   int64 `json:"durationMs"`
}

func normalizeDataFormat(filePath, format string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		switch strings.ToLower(filepath.Ext(filePath)) {
		case ".csv":
			f = "csv"
		case ".json", ".ndjson", ".jsonl":
			f = "json"
		}
	}
	if f != "csv" && f != "json" {
		return "", fmt.Errorf("unsupported import format %q (use csv or json)", format)
	}
	return f, nil
}

func openRegularImportFile(filePath string) (*os.File, os.FileInfo, error) {
	clean := filepath.Clean(strings.TrimSpace(filePath))
	if clean == "" || clean == "." {
		return nil, nil, fmt.Errorf("import file path is required")
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("import file must be a regular non-symlink file")
	}
	if info.Size() > maxImportFileBytes {
		return nil, nil, fmt.Errorf("import file exceeds %d MiB limit", maxImportFileBytes>>20)
	}
	fh, err := os.Open(clean)
	if err != nil {
		return nil, nil, err
	}
	return fh, info, nil
}

func formatJSONCell(v any) (string, bool) {
	if v == nil {
		return "", true
	}
	switch x := v.(type) {
	case string:
		return x, false
	case bool:
		if x {
			return "1", false
		}
		return "0", false
	case float64:
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x)), false
		}
		return fmt.Sprintf("%g", x), false
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprintf("%v", x), false
		}
		return string(b), false
	}
}

// PreviewDataFile inspects up to 10 sample rows from a CSV or JSON/NDJSON file.
func PreviewDataFile(filePath, format string) (ImportPreview, error) {
	fmtName, err := normalizeDataFormat(filePath, format)
	if err != nil {
		return ImportPreview{}, err
	}
	fh, info, err := openRegularImportFile(filePath)
	if err != nil {
		return ImportPreview{}, err
	}
	defer func() { _ = fh.Close() }()

	if fmtName == "csv" {
		r := csv.NewReader(io.LimitReader(fh, maxImportFileBytes))
		r.FieldsPerRecord = -1
		header, err := r.Read()
		if err != nil {
			return ImportPreview{}, fmt.Errorf("read csv header: %w", err)
		}
		if len(header) > maxImportColumns {
			return ImportPreview{}, fmt.Errorf("csv exceeds %d column limit", maxImportColumns)
		}
		sample := make([][]string, 0, maxImportPreviewRows)
		var sampleBytes int64
		for len(sample) < maxImportPreviewRows {
			rec, rerr := r.Read()
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				return ImportPreview{}, fmt.Errorf("read csv row: %w", rerr)
			}
			sample = append(sample, rec)
			for _, cell := range rec {
				sampleBytes += int64(len(cell)) + 1
			}
		}
		est := len(sample)
		if len(sample) > 0 && sampleBytes > 0 && info.Size() > sampleBytes {
			est = int(info.Size() / max(1, sampleBytes/int64(len(sample))))
		}
		return ImportPreview{Format: "csv", Columns: header, SampleRows: sample, TotalEstimate: est}, nil
	}

	objs, err := readJSONObjectsSample(bufio.NewReader(io.LimitReader(fh, maxImportFileBytes)), maxImportPreviewRows)
	if err != nil {
		return ImportPreview{}, err
	}
	colSet := make(map[string]bool)
	for _, o := range objs {
		for k := range o {
			colSet[k] = true
		}
	}
	cols := make([]string, 0, len(colSet))
	for k := range colSet {
		cols = append(cols, k)
	}
	sort.Strings(cols)
	if len(cols) > maxImportColumns {
		cols = cols[:maxImportColumns]
	}
	sample := make([][]string, 0, len(objs))
	for _, o := range objs {
		row := make([]string, len(cols))
		for i, c := range cols {
			if val, ok := o[c]; ok {
				s, isNull := formatJSONCell(val)
				if !isNull {
					row[i] = s
				}
			}
		}
		sample = append(sample, row)
	}
	return ImportPreview{Format: "json", Columns: cols, SampleRows: sample, TotalEstimate: len(sample)}, nil
}

func readJSONObjectsSample(br *bufio.Reader, limit int) ([]map[string]any, error) {
	dec := json.NewDecoder(br)
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("parse json: %w", err)
	}
	var out []map[string]any
	if d, ok := tok.(json.Delim); ok && d == '[' {
		for dec.More() && (limit <= 0 || len(out) < limit) {
			var obj map[string]any
			if err := dec.Decode(&obj); err != nil {
				return nil, fmt.Errorf("parse json array element: %w", err)
			}
			out = append(out, obj)
		}
		return out, nil
	}
	// NDJSON fallback: restart from buffered token won't work cleanly if token consumed '{', so re-read via MultiReader for single object.
	if d, ok := tok.(json.Delim); ok && d == '{' {
		var rest strings.Builder
		rest.WriteByte('{')
		raw, err := io.ReadAll(io.LimitReader(br, 2<<20))
		if err != nil {
			return nil, err
		}
		rest.Write(raw)
		nd := json.NewDecoder(strings.NewReader(rest.String()))
		for limit <= 0 || len(out) < limit {
			var obj map[string]any
			err := nd.Decode(&obj)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("parse ndjson object: %w", err)
			}
			out = append(out, obj)
		}
		return out, nil
	}
	return nil, fmt.Errorf("expected JSON array or object stream")
}

// ImportDataFile streams CSV or JSON/NDJSON rows into a database table using chunked parameterized transactions.
func (m *Manager) ImportDataFile(ctx context.Context, conn store.DBConnection, password string, req ImportDataRequest) (ImportDataResult, error) {
	if conn.ReadOnly {
		return ImportDataResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.EqualFold(conn.Env, "production") && !req.ConfirmProd {
		return ImportDataResult{}, fmt.Errorf("production import requires explicit confirmation")
	}
	fmtName, err := normalizeDataFormat(req.FilePath, req.Format)
	if err != nil {
		return ImportDataResult{}, err
	}
	quotedTable, err := quoteIdent(conn.Engine, strings.TrimSpace(req.Table))
	if err != nil {
		return ImportDataResult{}, err
	}
	fh, _, err := openRegularImportFile(req.FilePath)
	if err != nil {
		return ImportDataResult{}, err
	}
	defer func() { _ = fh.Close() }()

	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return ImportDataResult{}, err
	}
	defer release()

	start := time.Now()
	inserted := 0

	flushBatch := func(cols []string, rows [][]any) error {
		if len(rows) == 0 || len(cols) == 0 {
			return nil
		}
		quotedCols := make([]string, len(cols))
		for i, c := range cols {
			qc, qerr := quoteIdent(conn.Engine, c)
			if qerr != nil {
				return qerr
			}
			quotedCols[i] = qc
		}
		phs := make([]string, len(cols))
		for i := range cols {
			phs[i] = placeholder(conn.Engine, i+1)
		}
		stmtSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
			quotedTable, strings.Join(quotedCols, ", "), strings.Join(phs, ", "))

		tx, err := handle.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		execErr := func() error {
			stmt, err := tx.PrepareContext(ctx, stmtSQL)
			if err != nil {
				return err
			}
			defer func() { _ = stmt.Close() }()
			for _, row := range rows {
				if _, err := stmt.ExecContext(ctx, row...); err != nil {
					return err
				}
			}
			return nil
		}()
		if execErr != nil {
			_ = tx.Rollback()
			return execErr
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		inserted += len(rows)
		return nil
	}

	if fmtName == "csv" {
		r := csv.NewReader(io.LimitReader(fh, maxImportFileBytes))
		r.FieldsPerRecord = -1
		var srcCols []string
		if req.HasHeader {
			hdr, herr := r.Read()
			if herr != nil {
				return ImportDataResult{}, fmt.Errorf("read csv header: %w", herr)
			}
			srcCols = hdr
		} else {
			for k := range req.ColumnMap {
				srcCols = append(srcCols, k)
			}
			sort.Strings(srcCols)
		}
		if len(srcCols) == 0 || len(srcCols) > maxImportColumns {
			return ImportDataResult{}, fmt.Errorf("invalid csv column count (%d)", len(srcCols))
		}
		targetCols := make([]string, 0, len(srcCols))
		srcIdx := make([]int, 0, len(srcCols))
		for i, sc := range srcCols {
			tc := strings.TrimSpace(sc)
			if len(req.ColumnMap) > 0 {
				mapped, ok := req.ColumnMap[sc]
				if !ok || strings.TrimSpace(mapped) == "" {
					continue
				}
				tc = strings.TrimSpace(mapped)
			}
			if _, err := quoteIdent(conn.Engine, tc); err != nil {
				return ImportDataResult{}, err
			}
			targetCols = append(targetCols, tc)
			srcIdx = append(srcIdx, i)
		}
		if len(targetCols) == 0 {
			return ImportDataResult{}, fmt.Errorf("no columns mapped for import")
		}
		batch := make([][]any, 0, maxImportDataBatch)
		for {
			rec, rerr := r.Read()
			if errors.Is(rerr, io.EOF) {
				break
			}
			if rerr != nil {
				return ImportDataResult{}, fmt.Errorf("read csv row: %w", rerr)
			}
			row := make([]any, len(srcIdx))
			for i, idx := range srcIdx {
				if idx < len(rec) {
					row[i] = rec[idx]
				}
			}
			batch = append(batch, row)
			if len(batch) >= maxImportDataBatch {
				if err := flushBatch(targetCols, batch); err != nil {
					return ImportDataResult{}, err
				}
				batch = batch[:0]
			}
		}
		if err := flushBatch(targetCols, batch); err != nil {
			return ImportDataResult{}, err
		}
		return ImportDataResult{RowsInserted: inserted, DurationMs: time.Since(start).Milliseconds()}, nil
	}

	objs, err := readJSONObjectsAll(io.LimitReader(fh, maxImportFileBytes))
	if err != nil {
		return ImportDataResult{}, err
	}
	if len(objs) == 0 {
		return ImportDataResult{RowsInserted: 0, DurationMs: time.Since(start).Milliseconds()}, nil
	}
	colSet := make(map[string]bool)
	for _, o := range objs {
		for k := range o {
			colSet[k] = true
		}
	}
	srcCols := make([]string, 0, len(colSet))
	for k := range colSet {
		srcCols = append(srcCols, k)
	}
	sort.Strings(srcCols)
	targetCols := make([]string, 0, len(srcCols))
	mappedSrc := make([]string, 0, len(srcCols))
	for _, sc := range srcCols {
		tc := sc
		if len(req.ColumnMap) > 0 {
			mapped, ok := req.ColumnMap[sc]
			if !ok || strings.TrimSpace(mapped) == "" {
				continue
			}
			tc = strings.TrimSpace(mapped)
		}
		if _, err := quoteIdent(conn.Engine, tc); err != nil {
			return ImportDataResult{}, err
		}
		targetCols = append(targetCols, tc)
		mappedSrc = append(mappedSrc, sc)
	}
	if len(targetCols) == 0 {
		return ImportDataResult{}, fmt.Errorf("no columns mapped for import")
	}
	batch := make([][]any, 0, maxImportDataBatch)
	for _, o := range objs {
		row := make([]any, len(mappedSrc))
		for i, sc := range mappedSrc {
			if val, ok := o[sc]; ok {
				s, isNull := formatJSONCell(val)
				if !isNull {
					row[i] = s
				}
			}
		}
		batch = append(batch, row)
		if len(batch) >= maxImportDataBatch {
			if err := flushBatch(targetCols, batch); err != nil {
				return ImportDataResult{}, err
			}
			batch = batch[:0]
		}
	}
	if err := flushBatch(targetCols, batch); err != nil {
		return ImportDataResult{}, err
	}
	return ImportDataResult{RowsInserted: inserted, DurationMs: time.Since(start).Milliseconds()}, nil
}

func readJSONObjectsAll(r io.Reader) ([]map[string]any, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxImportFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxImportFileBytes {
		return nil, fmt.Errorf("json import exceeds %d MiB limit", maxImportFileBytes>>20)
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var out []map[string]any
		if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
			return nil, fmt.Errorf("parse json array: %w", err)
		}
		return out, nil
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	var out []map[string]any
	for {
		var obj map[string]any
		err := dec.Decode(&obj)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse ndjson: %w", err)
		}
		out = append(out, obj)
	}
	return out, nil
}

// GetSchemaCompletion returns a tableName -> []columnName map for SQL editor autocomplete.
func (m *Manager) GetSchemaCompletion(conn store.DBConnection, password string) (map[string][]string, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	schema, err := loadSchemaMapWithHandle(ctx, handle, conn.Engine)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(schema))
	for table, cols := range schema {
		names := make([]string, 0, len(cols))
		for _, c := range cols {
			names = append(names, c.Name)
		}
		out[table] = names
	}
	return out, nil
}

// ListForeignKeys returns foreign key edges for table (or all tables if table is empty).
func (m *Manager) ListForeignKeys(conn store.DBConnection, password, table string) ([]ForeignKeyEdge, error) {
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var tables []string
	if strings.TrimSpace(table) != "" {
		tables = []string{strings.TrimSpace(table)}
	} else {
		schema, err := loadSchemaMapWithHandle(ctx, handle, conn.Engine)
		if err != nil {
			return nil, err
		}
		tables = make([]string, 0, len(schema))
		for t := range schema {
			tables = append(tables, t)
		}
		sort.Strings(tables)
	}
	return listForeignKeysWithHandle(ctx, handle, conn.Engine, tables)
}
