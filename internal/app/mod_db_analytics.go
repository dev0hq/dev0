package app

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/db"
)

type analyticsCancelEntry struct {
	cancel context.CancelFunc
}

var activeAnalyticsCancels sync.Map

// FileAnalyticsExportResult reports metadata from a streaming NDJSON or Parquet analytics export.
type FileAnalyticsExportResult struct {
	Path     string `json:"path"`
	Format   string `json:"format"`
	RowCount int    `json:"rowCount"`
}

// InspectAnalyticsFile validates a local CSV, JSONL, Redis keyspace JSONL snapshot, or Parquet file
// and returns its schema without buffering rows into heap memory.
func (api *DBAPI) InspectAnalyticsFile(path, format string) (db.AnalyticsSourceSummary, error) {
	if _, _, err := api.m.state(); err != nil {
		return db.AnalyticsSourceSummary{}, err
	}
	return db.InspectAnalyticsFile(path, format)
}

// RunFileAnalyticsQuery runs an ad-hoc read-only SQL query joining local CSV/JSONL/Redis-snapshot/Parquet
// files in bounded streaming batches using pure-Go modernc.org/sqlite (zero CGO, zero Docker).
// Passing req.QueryID allows CancelFileAnalyticsQuery to interrupt execution via sqlite3_interrupt.
// Concurrent queries with the same non-empty QueryID are rejected safely without clobbering cancel handles.
func (api *DBAPI) RunFileAnalyticsQuery(req db.FileAnalyticsRequest) (db.FileAnalyticsResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.FileAnalyticsResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx := parentCtx
	if qid := strings.TrimSpace(req.QueryID); qid != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(parentCtx)
		entry := &analyticsCancelEntry{cancel: cancel}
		if _, loaded := activeAnalyticsCancels.LoadOrStore(qid, entry); loaded {
			cancel()
			return db.FileAnalyticsResult{}, fmt.Errorf("analytics query id %q is already running", qid)
		}
		defer func() {
			activeAnalyticsCancels.CompareAndDelete(qid, entry)
			cancel()
		}()
	}
	return db.RunFileAnalyticsQuery(ctx, req)
}

// CancelFileAnalyticsQuery cancels an in-flight RunFileAnalyticsQuery identified by queryID.
func (api *DBAPI) CancelFileAnalyticsQuery(queryID string) bool {
	if _, _, err := api.m.state(); err != nil {
		return false
	}
	qid := strings.TrimSpace(queryID)
	if qid == "" {
		return false
	}
	v, ok := activeAnalyticsCancels.LoadAndDelete(qid)
	if !ok {
		return false
	}
	if entry, ok := v.(*analyticsCancelEntry); ok && entry != nil && entry.cancel != nil {
		entry.cancel()
		return true
	}
	return false
}

// ExportFileAnalyticsNDJSON runs req and writes results atomically to outPath as NDJSON.
func (api *DBAPI) ExportFileAnalyticsNDJSON(req db.FileAnalyticsRequest, outPath string) (FileAnalyticsExportResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return FileAnalyticsExportResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	saved, count, err := db.ExportFileAnalyticsNDJSON(parentCtx, req, outPath)
	if err != nil {
		return FileAnalyticsExportResult{}, err
	}
	return FileAnalyticsExportResult{Path: saved, Format: "ndjson", RowCount: count}, nil
}

// ExportFileAnalyticsParquet runs req and writes results atomically to outPath as uncompressed PLAIN Parquet.
func (api *DBAPI) ExportFileAnalyticsParquet(req db.FileAnalyticsRequest, outPath string) (FileAnalyticsExportResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return FileAnalyticsExportResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	saved, count, err := db.ExportFileAnalyticsParquet(parentCtx, req, outPath)
	if err != nil {
		return FileAnalyticsExportResult{}, err
	}
	return FileAnalyticsExportResult{Path: saved, Format: "parquet", RowCount: count}, nil
}
