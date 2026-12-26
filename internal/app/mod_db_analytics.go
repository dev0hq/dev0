package app

import (
	"context"

	"github.com/dev0hq/dev0/internal/db"
)

// InspectAnalyticsFile validates a local CSV, JSONL, or Redis keyspace JSONL snapshot and returns its schema.
func (api *DBAPI) InspectAnalyticsFile(path, format string) (db.AnalyticsSourceSummary, error) {
	if _, _, err := api.m.state(); err != nil {
		return db.AnalyticsSourceSummary{}, err
	}
	return db.InspectAnalyticsFile(path, format)
}

// RunFileAnalyticsQuery runs an ad-hoc read-only SQL query joining local CSV/JSONL/Redis-snapshot files
// using the pure-Go in-memory modernc.org/sqlite engine (zero CGO, zero Docker).
func (api *DBAPI) RunFileAnalyticsQuery(req db.FileAnalyticsRequest) (db.FileAnalyticsResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.FileAnalyticsResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	return db.RunFileAnalyticsQuery(parentCtx, req)
}
