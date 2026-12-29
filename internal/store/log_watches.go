package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

const (
	maxLogWatchItemsPerWorkspace = 16
	logWatchSetsDDL              = `CREATE TABLE IF NOT EXISTS log_watch_sets (
		workspace_key TEXT NOT NULL,
		path TEXT NOT NULL,
		parser TEXT NOT NULL DEFAULT 'auto',
		created_at TEXT NOT NULL,
		PRIMARY KEY (workspace_key, path)
	);
	CREATE INDEX IF NOT EXISTS idx_log_watch_sets_ws
		ON log_watch_sets (workspace_key, created_at ASC);`
)

// LogWatchItem represents one persisted tail-watch target scoped to a workspace key.
type LogWatchItem struct {
	WorkspaceKey string `json:"workspaceKey"`
	Path         string `json:"path"`
	Parser       string `json:"parser"`
	CreatedAt    string `json:"createdAt"`
}

func normalizeWorkspaceKey(wsKey string) string {
	k := strings.TrimSpace(wsKey)
	if k == "" {
		return "default"
	}
	return k
}

// MigrateLogWatchSets idempotently creates log_watch_sets under its own module migration namespace.
func (d *DB) MigrateLogWatchSets() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.logWatchesInit.run(func() error {
		return d.ApplyModuleMigrations("logs_watches", []Migration{
			{
				Version: 1,
				DDL:     logWatchSetsDDL,
			},
		})
	})
}

// ListLogWatchSets returns persisted tail-watch entries for workspaceKey.
func (d *DB) ListLogWatchSets(workspaceKey string) ([]LogWatchItem, error) {
	if d == nil || d.sql == nil {
		return []LogWatchItem{}, nil
	}
	if err := d.MigrateLogWatchSets(); err != nil {
		return nil, err
	}
	ws := normalizeWorkspaceKey(workspaceKey)
	rows, err := d.sql.QueryContext(context.Background(),
		`SELECT workspace_key, path, parser, created_at
		 FROM log_watch_sets
		 WHERE workspace_key = ?
		 ORDER BY created_at ASC, path ASC`,
		ws,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]LogWatchItem, 0)
	for rows.Next() {
		var item LogWatchItem
		if err := rows.Scan(&item.WorkspaceKey, &item.Path, &item.Parser, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// SaveLogWatchSet atomically replaces the persisted tail-watch set for workspaceKey (capped at 16 items).
func (d *DB) SaveLogWatchSet(workspaceKey string, items []LogWatchItem) error {
	if d == nil || d.sql == nil {
		return fmt.Errorf("database unavailable")
	}
	if err := d.MigrateLogWatchSets(); err != nil {
		return err
	}
	ws := normalizeWorkspaceKey(workspaceKey)
	seen := make(map[string]struct{}, len(items))
	clean := make([]LogWatchItem, 0, min(len(items), maxLogWatchItemsPerWorkspace))
	now := time.Now().UTC().Format(time.RFC3339)
	for _, raw := range items {
		p := strings.TrimSpace(raw.Path)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		parser := strings.TrimSpace(raw.Parser)
		if parser == "" {
			parser = "auto"
		}
		clean = append(clean, LogWatchItem{
			WorkspaceKey: ws,
			Path:         p,
			Parser:       parser,
			CreatedAt:    now,
		})
		if len(clean) >= maxLogWatchItemsPerWorkspace {
			break
		}
	}

	tx, err := d.sql.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(context.Background(), `DELETE FROM log_watch_sets WHERE workspace_key = ?`, ws); err != nil {
		return err
	}
	for _, item := range clean {
		if _, err := tx.ExecContext(context.Background(),
			`INSERT INTO log_watch_sets (workspace_key, path, parser, created_at) VALUES (?, ?, ?, ?)`,
			item.WorkspaceKey, item.Path, item.Parser, item.CreatedAt,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteLogWatchItem removes a single persisted watch target from workspaceKey.
func (d *DB) DeleteLogWatchItem(workspaceKey, path string) error {
	if d == nil || d.sql == nil {
		return nil
	}
	if err := d.MigrateLogWatchSets(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(context.Background(),
		`DELETE FROM log_watch_sets WHERE workspace_key = ? AND path = ?`,
		normalizeWorkspaceKey(workspaceKey), strings.TrimSpace(path),
	)
	return err
}
