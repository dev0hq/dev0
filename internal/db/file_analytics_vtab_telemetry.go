package db

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	maxVtabScanRows           = 2_000_000
	vtabJSONLFullScanMaxBytes = 4 << 20 // 4 MiB
	vtabJSONLSchemaSampleRows = 4096
)

var (
	vtabTrackerSeq atomic.Uint64
	vtabTrackers   sync.Map // map[string]*vtabQueryTracker
)

type vtabSourceStats struct {
	mu          sync.Mutex
	format      string
	columns     []string
	estRows     int64
	maxRowsSeen atomic.Int64
	truncated   atomic.Bool
}

func (s *vtabSourceStats) setMeta(format string, cols []string, estRows int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.format = format
	s.columns = append([]string(nil), cols...)
	s.estRows = estRows
	s.mu.Unlock()
}

func (s *vtabSourceStats) recordRow(rowid int64) {
	if s == nil {
		return
	}
	for {
		cur := s.maxRowsSeen.Load()
		if rowid <= cur {
			return
		}
		if s.maxRowsSeen.CompareAndSwap(cur, rowid) {
			return
		}
	}
}

func (s *vtabSourceStats) setTruncated() {
	if s == nil {
		return
	}
	s.truncated.Store(true)
}

func (s *vtabSourceStats) snapshot(isParquet bool) (format string, cols []string, rowCount int, truncated bool) {
	if s == nil {
		return "", nil, 0, false
	}
	s.mu.Lock()
	format = s.format
	cols = append([]string(nil), s.columns...)
	est := s.estRows
	s.mu.Unlock()
	rows := s.maxRowsSeen.Load()
	if isParquet && est > rows {
		rows = est
	}
	if rows > int64(^uint(0)>>1) {
		rows = int64(^uint(0) >> 1)
	}
	return format, cols, int(rows), s.truncated.Load()
}

type vtabQueryTracker struct {
	token       string
	ctx         context.Context
	rowsScanned atomic.Int64
	bytesRead   atomic.Int64
	mu          sync.Mutex
	sources     map[string]*vtabSourceStats
}

func newVtabQueryTracker(ctx context.Context) *vtabQueryTracker {
	tok := "vtab-" + strconv.FormatUint(vtabTrackerSeq.Add(1), 10)
	tr := &vtabQueryTracker{
		token:   tok,
		ctx:     ctx,
		sources: make(map[string]*vtabSourceStats),
	}
	vtabTrackers.Store(tok, tr)
	return tr
}

func lookupVtabTracker(token string) *vtabQueryTracker {
	if token == "" {
		return nil
	}
	if v, ok := vtabTrackers.Load(token); ok {
		if tr, ok := v.(*vtabQueryTracker); ok {
			return tr
		}
	}
	return nil
}

func (t *vtabQueryTracker) release() {
	if t != nil {
		vtabTrackers.Delete(t.token)
	}
}

func (t *vtabQueryTracker) ensureSource(key string) *vtabSourceStats {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.sources[key]
	if st == nil {
		st = &vtabSourceStats{}
		t.sources[key] = st
	}
	return st
}

func (t *vtabQueryTracker) getSource(key string) *vtabSourceStats {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sources[key]
}

type countingReader struct {
	r       io.Reader
	counter *atomic.Int64
}

func (cr *countingReader) Read(p []byte) (int, error) {
	n, err := cr.r.Read(p)
	if n > 0 && cr.counter != nil {
		cr.counter.Add(int64(n))
	}
	return n, err
}

// sampleJSONLSchemaForVtab infers JSONL schema without reading huge (> 4 MiB) files end-to-end.
// For redis_jsonl snapshots it returns immediately after inspecting the first valid record.
func sampleJSONLSchemaForVtab(ctx context.Context, path, mode string, fileSize int64) (string, []string, []string, int64, error) {
	if fileSize <= vtabJSONLFullScanMaxBytes {
		detected, rawCols, cols, count, _, err := inspectJSONLSchema(ctx, path, mode, maxAnalyticsRows)
		return detected, rawCols, cols, int64(count), err
	}
	f, err := os.Open(path) //nolint:gosec // G304: path validated by validateAnalyticsVtabFilePath
	if err != nil {
		return "", nil, nil, 0, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), maxAnalyticsLineBytes)

	keySet := make(map[string]bool)
	count := 0
	detected := mode
	for scanner.Scan() {
		if ctx != nil && ctx.Err() != nil {
			return "", nil, nil, int64(count), ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			return "", nil, nil, int64(count), fmt.Errorf("invalid JSONL record on line %d: %w", count+1, err)
		}
		if count == 0 && (mode == "redis_jsonl" || (mode == "jsonl" && isRedisSnapshotHeader(obj))) {
			detected = "redis_jsonl"
			return detected, redisSnapshotCols, redisSnapshotCols, 0, nil
		}
		for k := range obj {
			if len(keySet) < maxAnalyticsColumns || keySet[k] {
				keySet[k] = true
			}
		}
		count++
		if count >= vtabJSONLSchemaSampleRows {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", nil, nil, int64(count), fmt.Errorf("read JSONL schema sample: %w", err)
	}
	rawCols := make([]string, 0, len(keySet))
	for k := range keySet {
		rawCols = append(rawCols, k)
	}
	sort.Strings(rawCols)
	if len(rawCols) > maxAnalyticsColumns {
		rawCols = rawCols[:maxAnalyticsColumns]
	}
	return detected, rawCols, dedupeAnalyticsColumns(rawCols), int64(count), nil
}
