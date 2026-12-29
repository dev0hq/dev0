package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// BackupKeyringRef stores metadata for a standalone backup encryption passphrase
// whose secret lives exclusively in the OS keyring under PassphraseRef.
type BackupKeyringRef struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	PassphraseRef string `json:"passphraseRef"`
	CreatedAt     string `json:"createdAt"`
}

func backupKeyringRefsMigration() store.Migration {
	return store.Migration{
		Version: 4,
		DDL: `CREATE TABLE IF NOT EXISTS db_backup_keyring_refs (
			id TEXT PRIMARY KEY,
			label TEXT NOT NULL,
			passphrase_ref TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
	}
}

// ListDBBackupKeyringRefs returns standalone OS keyring passphrase references (never plaintext secrets).
func (api *DBAPI) ListDBBackupKeyringRefs() ([]BackupKeyringRef, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	rows, err := deps.DB.SQL().QueryContext(context.Background(),
		`SELECT id, label, passphrase_ref, created_at FROM db_backup_keyring_refs ORDER BY label, id`,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]BackupKeyringRef, 0)
	for rows.Next() {
		var r BackupKeyringRef
		if err := rows.Scan(&r.ID, &r.Label, &r.PassphraseRef, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveDBBackupKeyringRef stores passphrase in the OS keyring under a new opaque reference
// and persists only the metadata row in SQLite.
func (api *DBAPI) SaveDBBackupKeyringRef(label, passphrase string) (BackupKeyringRef, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return BackupKeyringRef{}, err
	}
	if deps.Secrets == nil {
		return BackupKeyringRef{}, fmt.Errorf("OS keyring secret store is unavailable")
	}
	cleanLabel := strings.TrimSpace(label)
	if cleanLabel == "" {
		return BackupKeyringRef{}, fmt.Errorf("label is required for backup keyring reference")
	}
	if strings.TrimSpace(passphrase) == "" {
		return BackupKeyringRef{}, fmt.Errorf("passphrase is required")
	}
	id, err := store.NewSecretRef("bkref")
	if err != nil {
		return BackupKeyringRef{}, err
	}
	passRef, err := store.NewSecretRef("bakpass")
	if err != nil {
		return BackupKeyringRef{}, err
	}
	if err := deps.Secrets.Set(passRef, passphrase); err != nil {
		return BackupKeyringRef{}, fmt.Errorf("store backup passphrase in OS keyring: %w", err)
	}
	createdAt := time.Now().UTC().Format(time.RFC3339)
	if _, err := deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO db_backup_keyring_refs (id, label, passphrase_ref, created_at) VALUES (?, ?, ?, ?)`,
		id, cleanLabel, passRef, createdAt,
	); err != nil {
		_ = deps.Secrets.Delete(passRef)
		return BackupKeyringRef{}, err
	}
	return BackupKeyringRef{
		ID:            id,
		Label:         cleanLabel,
		PassphraseRef: passRef,
		CreatedAt:     createdAt,
	}, nil
}

// DeleteDBBackupKeyringRef removes a standalone keyring reference row and deletes its OS keyring secret.
func (api *DBAPI) DeleteDBBackupKeyringRef(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return fmt.Errorf("backup keyring reference id is required")
	}
	var passRef string
	err = deps.DB.SQL().QueryRowContext(context.Background(),
		`SELECT passphrase_ref FROM db_backup_keyring_refs WHERE id = ?`, trimmed,
	).Scan(&passRef)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if passRef != "" && deps.Secrets != nil {
		_ = deps.Secrets.Delete(passRef)
	}
	_, err = deps.DB.SQL().ExecContext(context.Background(), `DELETE FROM db_backup_keyring_refs WHERE id = ?`, trimmed)
	return err
}
