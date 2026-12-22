package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const maxMigrationBackupBytes = 256 << 20 // 256 MiB safety cap

// BackupDBBeforeMigration creates an atomic 0600 pre-migration snapshot named
// dev0.v3.<timestamp>.bak.db alongside dbPath before destructive schema migrations run.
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
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", fmt.Errorf("stat sqlite db: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return "", nil
	}
	data, err := fsutil.ReadFileCapped(abs, maxMigrationBackupBytes)
	if err != nil {
		return "", fmt.Errorf("read sqlite db for backup: %w", err)
	}
	dir := filepath.Dir(abs)
	stamp := time.Now().UTC().Format("20060102-150405")
	target := filepath.Join(dir, fmt.Sprintf("dev0.v3.%s.bak.db", stamp))
	if _, statErr := os.Stat(target); statErr == nil {
		for i := 1; i < 1000; i++ {
			cand := filepath.Join(dir, fmt.Sprintf("dev0.v3.%s-%d.bak.db", stamp, i))
			if _, cerr := os.Stat(cand); errors.Is(cerr, os.ErrNotExist) {
				target = cand
				break
			}
		}
	}
	if err := fsutil.WriteAtomicTemp(dir, "dev0.v3.*.tmp", target, data, 0o600); err != nil {
		return "", fmt.Errorf("write pre-migration db backup: %w", err)
	}
	return target, nil
}

// BackupBeforeMigration flushes the WAL checkpoint and creates a dev0.v3.*.bak.db snapshot.
func (d *DB) BackupBeforeMigration() (string, error) {
	if d == nil || d.path == "" {
		return "", nil
	}
	if d.sql != nil {
		_, _ = d.sql.Exec(`PRAGMA wal_checkpoint(TRUNCATE);`)
	}
	return BackupDBBeforeMigration(d.path)
}
