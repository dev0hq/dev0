package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxMigrationBackupBytes = 256 << 20 // 256 MiB safety cap
	migrationBackupPrefix   = "dev0.bak."
	migrationBackupSuffix   = ".bak.db"
	defaultKeepDBBackups    = 5
)

// BackupDBBeforeMigration streams an atomic 0600 pre-migration snapshot named
// dev0.bak.<timestamp>.bak.db alongside dbPath before destructive schema migrations run,
// pruning older snapshots to keep the newest snapshots.
// Returns ("", nil) when dbPath is empty, ":memory:", or does not yet exist on disk.
func BackupDBBeforeMigration(dbPath string) (string, error) {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" || strings.HasPrefix(strings.ToLower(trimmed), "file::memory:") {
		return "", nil
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("resolve sqlite db path: %w", err)
	}
	src, err := os.Open(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("open sqlite db for backup: %w", err)
	}
	defer func() { _ = src.Close() }()

	info, err := src.Stat()
	if err != nil {
		return "", fmt.Errorf("stat sqlite db: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return "", nil
	}
	if info.Size() > maxMigrationBackupBytes {
		return "", fmt.Errorf("sqlite db exceeds %d byte backup cap", maxMigrationBackupBytes)
	}

	dir := filepath.Dir(abs)
	stamp := time.Now().UTC().Format("20060102-150405")
	target := filepath.Join(dir, migrationBackupPrefix+stamp+migrationBackupSuffix)
	if _, statErr := os.Stat(target); statErr == nil {
		for i := 1; i < 1000; i++ {
			cand := filepath.Join(dir, fmt.Sprintf("%s%s-%d%s", migrationBackupPrefix, stamp, i, migrationBackupSuffix))
			if _, cerr := os.Stat(cand); errors.Is(cerr, os.ErrNotExist) {
				target = cand
				break
			}
		}
	}

	tmp, err := os.CreateTemp(dir, migrationBackupPrefix+"*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp db backup: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("chmod temp db backup: %w", err)
	}
	written, err := io.Copy(tmp, io.LimitReader(src, maxMigrationBackupBytes+1))
	if err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("stream sqlite db backup: %w", err)
	}
	if written > maxMigrationBackupBytes {
		_ = tmp.Close()
		return "", fmt.Errorf("sqlite db exceeds %d byte backup cap", maxMigrationBackupBytes)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("sync temp db backup: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temp db backup: %w", err)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return "", fmt.Errorf("commit pre-migration db backup: %w", err)
	}
	cleanup = false

	fsutil.PruneBackups(dir, migrationBackupPrefix, defaultKeepDBBackups)
	return target, nil
}

// BackupBeforeMigration flushes the WAL checkpoint and creates a dev0.bak.*.bak.db snapshot.
func (d *DB) BackupBeforeMigration() (string, error) {
	if d == nil || d.path == "" {
		return "", nil
	}
	if d.sql != nil {
		_, _ = d.sql.ExecContext(context.Background(), `PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return BackupDBBeforeMigration(d.path)
}
