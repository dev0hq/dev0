package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	maxHTTPRunsPerCollection = 100
	maxHTTPRunsGlobal        = 250
	maxHTTPRunStepsJSONBytes = 256 << 10 // 256 KiB
)

// HTTPRunRecord persists a redacted summary and step breakdown of one Collection Runner execution.
type HTTPRunRecord struct {
	ID               string `json:"id"`
	CollectionID     string `json:"collectionId"`
	CollectionName   string `json:"collectionName"`
	EnvironmentID    string `json:"environmentId,omitempty"`
	TotalSteps       int    `json:"totalSteps"`
	ExecutedSteps    int    `json:"executedSteps"`
	PassedSteps      int    `json:"passedSteps"`
	FailedSteps      int    `json:"failedSteps"`
	TotalAssertions  int    `json:"totalAssertions"`
	PassedAssertions int    `json:"passedAssertions"`
	FailedAssertions int    `json:"failedAssertions"`
	DurationMs       int64  `json:"durationMs"`
	Aborted          bool   `json:"aborted,omitempty"`
	ExecutedAt       string `json:"executedAt"`
	StepsJSON        string `json:"stepsJson"`
}

// MigrateHTTPRuns idempotently creates the http_collection_runs table using its own migration namespace.
func (d *DB) MigrateHTTPRuns() error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	return d.httpRunsInit.run(func() error {
		return d.ApplyModuleMigrations("http_runs", []Migration{
			{
				Version: 1,
				DDL: `CREATE TABLE IF NOT EXISTS http_collection_runs (
				id TEXT PRIMARY KEY,
				collection_id TEXT NOT NULL,
				collection_name TEXT NOT NULL,
				environment_id TEXT NOT NULL DEFAULT '',
				total_steps INTEGER NOT NULL DEFAULT 0,
				executed_steps INTEGER NOT NULL DEFAULT 0,
				passed_steps INTEGER NOT NULL DEFAULT 0,
				failed_steps INTEGER NOT NULL DEFAULT 0,
				total_assertions INTEGER NOT NULL DEFAULT 0,
				passed_assertions INTEGER NOT NULL DEFAULT 0,
				failed_assertions INTEGER NOT NULL DEFAULT 0,
				duration_ms INTEGER NOT NULL DEFAULT 0,
				aborted INTEGER NOT NULL DEFAULT 0,
				executed_at TEXT NOT NULL,
				steps_json TEXT NOT NULL DEFAULT '[]'
			);
			CREATE INDEX IF NOT EXISTS idx_http_collection_runs_col ON http_collection_runs(collection_id, executed_at DESC);`,
			},
		})
	})
}

// SaveHTTPRun redacts and persists a Collection Runner execution record with bounded retention.
func (d *DB) SaveHTTPRun(rec HTTPRunRecord) (HTTPRunRecord, error) {
	if err := d.MigrateHTTPRuns(); err != nil {
		return HTTPRunRecord{}, err
	}
	rec.CollectionID = strings.TrimSpace(rec.CollectionID)
	if rec.CollectionID == "" {
		return HTTPRunRecord{}, fmt.Errorf("collection id is required")
	}
	if strings.TrimSpace(rec.ID) == "" {
		id, err := NewSecretRef("hrun")
		if err != nil {
			return HTTPRunRecord{}, err
		}
		rec.ID = id
	}
	if strings.TrimSpace(rec.ExecutedAt) == "" {
		rec.ExecutedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	rec.CollectionName = Redact(strings.TrimSpace(rec.CollectionName))
	steps := Redact(rec.StepsJSON)
	if len(steps) > maxHTTPRunStepsJSONBytes {
		steps = "[]"
	}
	if strings.TrimSpace(steps) == "" {
		steps = "[]"
	}
	rec.StepsJSON = steps

	_, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO http_collection_runs (
			id, collection_id, collection_name, environment_id,
			total_steps, executed_steps, passed_steps, failed_steps,
			total_assertions, passed_assertions, failed_assertions,
			duration_ms, aborted, executed_at, steps_json
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.ID, rec.CollectionID, rec.CollectionName, rec.EnvironmentID,
		rec.TotalSteps, rec.ExecutedSteps, rec.PassedSteps, rec.FailedSteps,
		rec.TotalAssertions, rec.PassedAssertions, rec.FailedAssertions,
		rec.DurationMs, boolToInt(rec.Aborted), rec.ExecutedAt, rec.StepsJSON,
	)
	if err != nil {
		return HTTPRunRecord{}, fmt.Errorf("save http run: %w", err)
	}

	_, _ = d.sql.ExecContext(context.Background(),
		`DELETE FROM http_collection_runs WHERE collection_id = ? AND id NOT IN (
			SELECT id FROM http_collection_runs WHERE collection_id = ? ORDER BY executed_at DESC, rowid DESC LIMIT ?
		)`,
		rec.CollectionID, rec.CollectionID, maxHTTPRunsPerCollection,
	)
	_, _ = d.sql.ExecContext(context.Background(),
		`DELETE FROM http_collection_runs WHERE id NOT IN (
			SELECT id FROM http_collection_runs ORDER BY executed_at DESC, rowid DESC LIMIT ?
		)`,
		maxHTTPRunsGlobal,
	)
	return rec, nil
}

// ListHTTPRuns returns saved collection runs newest first, optionally filtered by collectionID.
func (d *DB) ListHTTPRuns(collectionID string, limit int) ([]HTTPRunRecord, error) {
	if err := d.MigrateHTTPRuns(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxHTTPRunsPerCollection {
		limit = 30
	}
	cid := strings.TrimSpace(collectionID)
	var (
		query string
		args  []any
	)
	if cid == "" {
		query = `SELECT id, collection_id, collection_name, environment_id, total_steps, executed_steps, passed_steps, failed_steps,
			total_assertions, passed_assertions, failed_assertions, duration_ms, aborted, executed_at, steps_json
			FROM http_collection_runs ORDER BY executed_at DESC, rowid DESC LIMIT ?`
		args = []any{limit}
	} else {
		query = `SELECT id, collection_id, collection_name, environment_id, total_steps, executed_steps, passed_steps, failed_steps,
			total_assertions, passed_assertions, failed_assertions, duration_ms, aborted, executed_at, steps_json
			FROM http_collection_runs WHERE collection_id = ? ORDER BY executed_at DESC, rowid DESC LIMIT ?`
		args = []any{cid, limit}
	}
	rows, err := d.sql.QueryContext(context.Background(), query, args...)
	if err != nil {
		return nil, fmt.Errorf("list http runs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]HTTPRunRecord, 0)
	for rows.Next() {
		var r HTTPRunRecord
		var aborted int
		if err := rows.Scan(
			&r.ID, &r.CollectionID, &r.CollectionName, &r.EnvironmentID,
			&r.TotalSteps, &r.ExecutedSteps, &r.PassedSteps, &r.FailedSteps,
			&r.TotalAssertions, &r.PassedAssertions, &r.FailedAssertions,
			&r.DurationMs, &aborted, &r.ExecutedAt, &r.StepsJSON,
		); err != nil {
			return nil, fmt.Errorf("scan http run: %w", err)
		}
		r.Aborted = aborted != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetHTTPRun loads a single persisted collection run record by ID.
func (d *DB) GetHTTPRun(id string) (HTTPRunRecord, error) {
	if err := d.MigrateHTTPRuns(); err != nil {
		return HTTPRunRecord{}, err
	}
	var r HTTPRunRecord
	var aborted int
	err := d.sql.QueryRowContext(context.Background(),
		`SELECT id, collection_id, collection_name, environment_id, total_steps, executed_steps, passed_steps, failed_steps,
			total_assertions, passed_assertions, failed_assertions, duration_ms, aborted, executed_at, steps_json
			FROM http_collection_runs WHERE id = ?`,
		strings.TrimSpace(id),
	).Scan(
		&r.ID, &r.CollectionID, &r.CollectionName, &r.EnvironmentID,
		&r.TotalSteps, &r.ExecutedSteps, &r.PassedSteps, &r.FailedSteps,
		&r.TotalAssertions, &r.PassedAssertions, &r.FailedAssertions,
		&r.DurationMs, &aborted, &r.ExecutedAt, &r.StepsJSON,
	)
	if err != nil {
		return HTTPRunRecord{}, fmt.Errorf("http run %q not found: %w", id, err)
	}
	r.Aborted = aborted != 0
	return r, nil
}

// ClearHTTPRuns removes run history for collectionID (or all collections when empty).
func (d *DB) ClearHTTPRuns(collectionID string) error {
	if err := d.MigrateHTTPRuns(); err != nil {
		return err
	}
	cid := strings.TrimSpace(collectionID)
	if cid == "" {
		_, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_collection_runs`)
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM http_collection_runs WHERE collection_id = ?`, cid)
	return err
}
