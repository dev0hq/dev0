package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	defaultBackupScheduleRetention = 7
	maxBackupScheduleRetention     = 365
	maxBackupScheduleErrBytes      = 512
)

var secretRefSafeRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:-]{0,127}$`)

// DBBackupSchedule persists a scheduled encrypted DEV0ENC1 database backup policy.
// PassphraseRef holds only an opaque OS keyring key; plaintext passphrases are never stored.
type DBBackupSchedule struct {
	ID            string `json:"id"`
	ConnectionID  string `json:"connectionId"`
	Label         string `json:"label"`
	Cron          string `json:"cron"`
	BackupDir     string `json:"backupDir"`
	Retention     int    `json:"retention"`
	PassphraseRef string `json:"passphraseRef"`
	Enabled       bool   `json:"enabled"`
	LastRunAt     string `json:"lastRunAt,omitempty"`
	LastStatus    string `json:"lastStatus,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	LastBackup    string `json:"lastBackup,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// MigrateDBBackupSchedules idempotently creates the db_backup_schedules table and index.
func (d *DB) MigrateDBBackupSchedules() error {
	if d == nil || d.sql == nil {
		return nil
	}
	return d.backupSchedInit.run(func() error {
		const ddl = `
	CREATE TABLE IF NOT EXISTS db_backup_schedules (
		id TEXT PRIMARY KEY,
		connection_id TEXT NOT NULL,
		label TEXT NOT NULL DEFAULT '',
		cron TEXT NOT NULL,
		backup_dir TEXT NOT NULL,
		retention INTEGER NOT NULL DEFAULT 7,
		passphrase_ref TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		last_run_at TEXT NOT NULL DEFAULT '',
		last_status TEXT NOT NULL DEFAULT '',
		last_error TEXT NOT NULL DEFAULT '',
		last_backup TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_db_backup_schedules_conn ON db_backup_schedules(connection_id);`
		_, err := d.sql.ExecContext(context.Background(), ddl)
		return err
	})
}

func validatePassphraseRef(ref string) error {
	if !secretRefSafeRe.MatchString(ref) {
		return fmt.Errorf("invalid passphraseRef format: store only an opaque OS keyring reference")
	}
	return nil
}

func clampScheduleRetention(n int) int {
	if n <= 0 {
		return defaultBackupScheduleRetention
	}
	if n > maxBackupScheduleRetention {
		return maxBackupScheduleRetention
	}
	return n
}

func sanitizeScheduleError(raw string) string {
	redacted := strings.TrimSpace(Redact(raw))
	if len(redacted) > maxBackupScheduleErrBytes {
		redacted = redacted[:maxBackupScheduleErrBytes] + "... [truncated]"
	}
	return redacted
}

// SaveDBBackupSchedule inserts or updates a scheduled encrypted backup record.
// It rejects empty IDs/connectionIDs/cron/backupDir and non-reference passphraseRef values.
func (d *DB) SaveDBBackupSchedule(s DBBackupSchedule) error {
	if err := d.MigrateDBBackupSchedules(); err != nil {
		return err
	}
	s.ID = strings.TrimSpace(s.ID)
	s.ConnectionID = strings.TrimSpace(s.ConnectionID)
	s.Label = strings.TrimSpace(s.Label)
	s.Cron = strings.TrimSpace(s.Cron)
	s.BackupDir = strings.TrimSpace(s.BackupDir)
	s.PassphraseRef = strings.TrimSpace(s.PassphraseRef)
	if s.ID == "" {
		return fmt.Errorf("backup schedule id is required")
	}
	if s.ConnectionID == "" {
		return fmt.Errorf("backup schedule connectionId is required")
	}
	if s.Cron == "" {
		return fmt.Errorf("backup schedule cron is required")
	}
	if s.BackupDir == "" {
		return fmt.Errorf("backup schedule backupDir is required")
	}
	if err := validatePassphraseRef(s.PassphraseRef); err != nil {
		return err
	}
	s.Retention = clampScheduleRetention(s.Retention)
	s.LastError = sanitizeScheduleError(s.LastError)
	if s.LastBackup != "" {
		s.LastBackup = filepath.Base(s.LastBackup)
	}
	now := nowISO()
	if s.CreatedAt == "" {
		s.CreatedAt = now
	}
	s.UpdatedAt = now
	en := 0
	if s.Enabled {
		en = 1
	}
	_, err := d.sql.ExecContext(context.Background(), `
		INSERT INTO db_backup_schedules (
			id, connection_id, label, cron, backup_dir, retention,
			passphrase_ref, enabled, last_run_at, last_status, last_error,
			last_backup, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			connection_id = excluded.connection_id,
			label = excluded.label,
			cron = excluded.cron,
			backup_dir = excluded.backup_dir,
			retention = excluded.retention,
			passphrase_ref = excluded.passphrase_ref,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
		s.ID, s.ConnectionID, s.Label, s.Cron, s.BackupDir, s.Retention,
		s.PassphraseRef, en, s.LastRunAt, s.LastStatus, s.LastError,
		s.LastBackup, s.CreatedAt, s.UpdatedAt,
	)
	return err
}

// GetDBBackupSchedule returns one backup schedule by ID, or (DBBackupSchedule{}, false, nil) if absent.
func (d *DB) GetDBBackupSchedule(id string) (DBBackupSchedule, bool, error) {
	if err := d.MigrateDBBackupSchedules(); err != nil {
		return DBBackupSchedule{}, false, err
	}
	var s DBBackupSchedule
	var en int
	err := d.sql.QueryRowContext(context.Background(), `
		SELECT id, connection_id, label, cron, backup_dir, retention,
		       passphrase_ref, enabled, last_run_at, last_status, last_error,
		       last_backup, created_at, updated_at
		FROM db_backup_schedules WHERE id = ?`, strings.TrimSpace(id)).
		Scan(&s.ID, &s.ConnectionID, &s.Label, &s.Cron, &s.BackupDir, &s.Retention,
			&s.PassphraseRef, &en, &s.LastRunAt, &s.LastStatus, &s.LastError,
			&s.LastBackup, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DBBackupSchedule{}, false, nil
	}
	if err != nil {
		return DBBackupSchedule{}, false, err
	}
	s.Enabled = en == 1
	return s, true, nil
}

// ListDBBackupSchedules returns saved backup schedules ordered by label and id.
// When connID is non-empty, only schedules for that connection are returned.
func (d *DB) ListDBBackupSchedules(connID string) ([]DBBackupSchedule, error) {
	if err := d.MigrateDBBackupSchedules(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(connID)
	var (
		rows *sql.Rows
		err  error
	)
	if trimmed == "" {
		rows, err = d.sql.QueryContext(context.Background(), `
			SELECT id, connection_id, label, cron, backup_dir, retention,
			       passphrase_ref, enabled, last_run_at, last_status, last_error,
			       last_backup, created_at, updated_at
			FROM db_backup_schedules ORDER BY label, id`)
	} else {
		rows, err = d.sql.QueryContext(context.Background(), `
			SELECT id, connection_id, label, cron, backup_dir, retention,
			       passphrase_ref, enabled, last_run_at, last_status, last_error,
			       last_backup, created_at, updated_at
			FROM db_backup_schedules WHERE connection_id = ? ORDER BY label, id`, trimmed)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]DBBackupSchedule, 0)
	for rows.Next() {
		var s DBBackupSchedule
		var en int
		if err := rows.Scan(&s.ID, &s.ConnectionID, &s.Label, &s.Cron, &s.BackupDir, &s.Retention,
			&s.PassphraseRef, &en, &s.LastRunAt, &s.LastStatus, &s.LastError,
			&s.LastBackup, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.Enabled = en == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// RecordDBBackupScheduleRun updates execution status metadata with redacted error text and backup basename.
func (d *DB) RecordDBBackupScheduleRun(id, status, lastErr, lastBackup, runAt string) error {
	if err := d.MigrateDBBackupSchedules(); err != nil {
		return err
	}
	if strings.TrimSpace(runAt) == "" {
		runAt = nowISO()
	}
	backupBase := ""
	if strings.TrimSpace(lastBackup) != "" {
		backupBase = filepath.Base(strings.TrimSpace(lastBackup))
	}
	_, err := d.sql.ExecContext(context.Background(), `
		UPDATE db_backup_schedules
		SET last_run_at = ?, last_status = ?, last_error = ?, last_backup = ?, updated_at = ?
		WHERE id = ?`,
		runAt,
		strings.TrimSpace(status),
		sanitizeScheduleError(lastErr),
		backupBase,
		nowISO(),
		strings.TrimSpace(id),
	)
	return err
}

// DeleteDBBackupSchedule removes a backup schedule record by ID.
func (d *DB) DeleteDBBackupSchedule(id string) error {
	if err := d.MigrateDBBackupSchedules(); err != nil {
		return err
	}
	_, err := d.sql.ExecContext(context.Background(), `DELETE FROM db_backup_schedules WHERE id = ?`, strings.TrimSpace(id))
	return err
}
