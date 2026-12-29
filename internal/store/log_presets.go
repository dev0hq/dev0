package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	maxLogFilterPresetNameLen = 80
	logFilterPresetsDDL       = `CREATE TABLE IF NOT EXISTS log_filter_presets (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		source TEXT NOT NULL DEFAULT 'all',
		level TEXT NOT NULL DEFAULT 'all',
		min_level TEXT NOT NULL DEFAULT '',
		search TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	);`
)

// LogFilterPreset persists a reusable log filter configuration in SQLite.
type LogFilterPreset struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Level     string `json:"level"`
	MinLevel  string `json:"minLevel"`
	Search    string `json:"search"`
	CreatedAt string `json:"createdAt"`
}

// MigrateLogFilterPresets idempotently creates the log_filter_presets table
// using the "logs" module migration namespace so it matches LogsModule.Migrations().
func (d *DB) MigrateLogFilterPresets() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.logPresetsInit.run(func() error {
		return d.ApplyModuleMigrations("logs", []Migration{
			{
				Version: 1,
				DDL:     logFilterPresetsDDL,
			},
		})
	})
}

// ListLogFilterPresets returns all saved log filter presets ordered by name.
func (d *DB) ListLogFilterPresets() ([]LogFilterPreset, error) {
	if d == nil || d.sql == nil {
		return []LogFilterPreset{}, nil
	}
	if err := d.MigrateLogFilterPresets(); err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(context.Background(),
		`SELECT id, name, source, level, min_level, search, created_at FROM log_filter_presets ORDER BY name ASC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]LogFilterPreset, 0)
	for rows.Next() {
		var p LogFilterPreset
		if err := rows.Scan(&p.ID, &p.Name, &p.Source, &p.Level, &p.MinLevel, &p.Search, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveLogFilterPreset inserts or updates a saved log filter preset.
func (d *DB) SaveLogFilterPreset(p LogFilterPreset) (LogFilterPreset, error) {
	if d == nil || d.sql == nil {
		return LogFilterPreset{}, fmt.Errorf("database unavailable")
	}
	if err := d.MigrateLogFilterPresets(); err != nil {
		return LogFilterPreset{}, err
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return LogFilterPreset{}, fmt.Errorf("preset name is required")
	}
	if len(p.Name) > maxLogFilterPresetNameLen {
		p.Name = p.Name[:maxLogFilterPresetNameLen]
	}
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return LogFilterPreset{}, fmt.Errorf("generate preset id: %w", err)
		}
		p.ID = hex.EncodeToString(b[:])
	}
	p.Source = strings.TrimSpace(p.Source)
	if p.Source == "" {
		p.Source = "all"
	}
	p.Level = strings.TrimSpace(p.Level)
	if p.Level == "" {
		p.Level = "all"
	}
	p.MinLevel = strings.TrimSpace(p.MinLevel)
	p.CreatedAt = time.Now().UTC().Format(time.RFC3339)

	_, err := d.sql.ExecContext(context.Background(),
		`INSERT INTO log_filter_presets (id, name, source, level, min_level, search, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   name = excluded.name,
		   source = excluded.source,
		   level = excluded.level,
		   min_level = excluded.min_level,
		   search = excluded.search`,
		p.ID, p.Name, p.Source, p.Level, p.MinLevel, p.Search, p.CreatedAt,
	)
	if err != nil {
		return LogFilterPreset{}, err
	}
	return p, nil
}

// DeleteLogFilterPreset removes a saved log filter preset by ID.
func (d *DB) DeleteLogFilterPreset(id string) error {
	if d == nil || d.sql == nil {
		return nil
	}
	if err := d.MigrateLogFilterPresets(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM log_filter_presets WHERE id = ?`, strings.TrimSpace(id))
	return err
}
