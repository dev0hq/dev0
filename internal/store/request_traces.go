package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	maxPinnedRequestTraces    = 50
	maxPinnedTraceDetailBytes = 256 << 10 // 256 KiB
)

// PinnedTraceRecord persists a redacted, size-bounded request trace snapshot in SQLite.
type PinnedTraceRecord struct {
	ID          string `json:"id"`
	ExchangeID  string `json:"exchangeId"`
	RequestID   string `json:"requestId,omitempty"`
	Method      string `json:"method"`
	URL         string `json:"url"`
	Host        string `json:"host"`
	StatusCode  int    `json:"statusCode"`
	DurationMs  int64  `json:"durationMs"`
	CapturedAt  string `json:"capturedAt"`
	StartedAtMs int64  `json:"startedAtMs"`
	DetailJSON  string `json:"detailJson"`
	PinnedAt    string `json:"pinnedAt"`
}

// MigrateRequestTraces idempotently creates the pinned_request_traces table in its own namespace.
func (d *DB) MigrateRequestTraces() error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	return d.reqTracesInit.run(func() error {
		return d.ApplyModuleMigrations("request_traces", []Migration{
			{
				Version: 1,
				DDL: `CREATE TABLE IF NOT EXISTS pinned_request_traces (
				id TEXT PRIMARY KEY,
				exchange_id TEXT NOT NULL DEFAULT '',
				request_id TEXT NOT NULL DEFAULT '',
				method TEXT NOT NULL,
				url TEXT NOT NULL,
				host TEXT NOT NULL DEFAULT '',
				status_code INTEGER NOT NULL DEFAULT 0,
				duration_ms INTEGER NOT NULL DEFAULT 0,
				captured_at TEXT NOT NULL DEFAULT '',
				started_at_ms INTEGER NOT NULL DEFAULT 0,
				detail_json TEXT NOT NULL,
				pinned_at TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_pinned_request_traces_at ON pinned_request_traces(pinned_at DESC);`,
			},
		})
	})
}

// SavePinnedTrace redacts, bounds, and persists a pinned request trace in SQLite.
func (d *DB) SavePinnedTrace(rec PinnedTraceRecord) (PinnedTraceRecord, error) {
	if err := d.MigrateRequestTraces(); err != nil {
		return PinnedTraceRecord{}, err
	}
	rec.ID = strings.TrimSpace(rec.ID)
	if rec.ID == "" {
		id, err := NewSecretRef("ptr")
		if err != nil {
			return PinnedTraceRecord{}, err
		}
		rec.ID = id
	}
	rec.URL = Redact(strings.TrimSpace(rec.URL))
	rec.Host = Redact(strings.TrimSpace(rec.Host))
	rec.RequestID = Redact(strings.TrimSpace(rec.RequestID))
	rec.Method = strings.ToUpper(strings.TrimSpace(rec.Method))
	detail := Redact(rec.DetailJSON)
	if len(detail) > maxPinnedTraceDetailBytes {
		return PinnedTraceRecord{}, fmt.Errorf("pinned trace exceeds %d KiB limit", maxPinnedTraceDetailBytes>>10)
	}
	if strings.TrimSpace(detail) == "" {
		return PinnedTraceRecord{}, fmt.Errorf("pinned trace detail JSON is required")
	}
	rec.DetailJSON = detail
	rec.PinnedAt = time.Now().UTC().Format(time.RFC3339Nano)

	_, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO pinned_request_traces (
			id, exchange_id, request_id, method, url, host,
			status_code, duration_ms, captured_at, started_at_ms, detail_json, pinned_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			exchange_id = excluded.exchange_id,
			request_id = excluded.request_id,
			method = excluded.method,
			url = excluded.url,
			host = excluded.host,
			status_code = excluded.status_code,
			duration_ms = excluded.duration_ms,
			captured_at = excluded.captured_at,
			started_at_ms = excluded.started_at_ms,
			detail_json = excluded.detail_json,
			pinned_at = excluded.pinned_at`,
		rec.ID, rec.ExchangeID, rec.RequestID, rec.Method, rec.URL, rec.Host,
		rec.StatusCode, rec.DurationMs, rec.CapturedAt, rec.StartedAtMs, rec.DetailJSON, rec.PinnedAt,
	)
	if err != nil {
		return PinnedTraceRecord{}, fmt.Errorf("save pinned trace: %w", err)
	}
	_, _ = d.sql.ExecContext(context.Background(),
		`DELETE FROM pinned_request_traces WHERE id NOT IN (
			SELECT id FROM pinned_request_traces ORDER BY pinned_at DESC, rowid DESC LIMIT ?
		)`,
		maxPinnedRequestTraces,
	)
	return rec, nil
}

// ListPinnedTraces returns pinned request traces newest first.
func (d *DB) ListPinnedTraces(limit int) ([]PinnedTraceRecord, error) {
	if err := d.MigrateRequestTraces(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > maxPinnedRequestTraces {
		limit = maxPinnedRequestTraces
	}
	rows, err := d.sql.QueryContext(context.Background(),
		`SELECT id, exchange_id, request_id, method, url, host, status_code, duration_ms, captured_at, started_at_ms, detail_json, pinned_at
		 FROM pinned_request_traces ORDER BY pinned_at DESC, rowid DESC LIMIT ?`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list pinned traces: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PinnedTraceRecord, 0)
	for rows.Next() {
		var r PinnedTraceRecord
		if err := rows.Scan(
			&r.ID, &r.ExchangeID, &r.RequestID, &r.Method, &r.URL, &r.Host,
			&r.StatusCode, &r.DurationMs, &r.CapturedAt, &r.StartedAtMs, &r.DetailJSON, &r.PinnedAt,
		); err != nil {
			return nil, fmt.Errorf("scan pinned trace: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetPinnedTrace fetches a single pinned request trace by ID.
func (d *DB) GetPinnedTrace(id string) (PinnedTraceRecord, error) {
	if err := d.MigrateRequestTraces(); err != nil {
		return PinnedTraceRecord{}, err
	}
	var r PinnedTraceRecord
	err := d.sql.QueryRowContext(context.Background(),
		`SELECT id, exchange_id, request_id, method, url, host, status_code, duration_ms, captured_at, started_at_ms, detail_json, pinned_at
		 FROM pinned_request_traces WHERE id = ?`,
		strings.TrimSpace(id),
	).Scan(
		&r.ID, &r.ExchangeID, &r.RequestID, &r.Method, &r.URL, &r.Host,
		&r.StatusCode, &r.DurationMs, &r.CapturedAt, &r.StartedAtMs, &r.DetailJSON, &r.PinnedAt,
	)
	if err != nil {
		return PinnedTraceRecord{}, fmt.Errorf("pinned trace %q not found: %w", id, err)
	}
	return r, nil
}

// DeletePinnedTrace removes a pinned request trace by ID.
func (d *DB) DeletePinnedTrace(id string) error {
	if err := d.MigrateRequestTraces(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM pinned_request_traces WHERE id = ?`, strings.TrimSpace(id))
	return err
}
