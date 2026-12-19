package vhosts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dev0hq/dev0/internal/fsutil"
)

const (
	maxEnvBytes   = 2 << 20 // 2 MiB
	maxEnvBackups = 5
)

// ReadEnv reads <projectDir>\.env or returns empty string when absent.
func ReadEnv(projectDir string) (string, error) {
	path := filepath.Join(projectDir, ".env")
	data, err := fsutil.ReadFileCapped(path, maxEnvBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	return string(data), nil
}

// WriteEnv saves <projectDir>\.env atomically and keeps a timestamped backup when overwriting.
func WriteEnv(projectDir, content string) (string, error) {
	path := filepath.Join(projectDir, ".env")
	backup := ""
	backupCreated := false
	prev, err := fsutil.ReadFileCapped(path, maxEnvBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read existing .env: %w", err)
	}
	if err == nil {
		backup = fsutil.UniqueBackupPath(path)
		if err := fsutil.WriteAtomicTemp(projectDir, ".env.bak.tmp-*", backup, prev, 0o600); err != nil {
			return "", fmt.Errorf("backup .env: %w", err)
		}
		backupCreated = true
	}
	if err := fsutil.WriteAtomicTemp(projectDir, ".env.tmp-*", path, []byte(content), 0o600); err != nil {
		if backupCreated {
			_ = os.Remove(backup)
		}
		return "", fmt.Errorf("commit .env: %w", err)
	}
	if backupCreated {
		fsutil.PruneBackups(projectDir, ".env.bak-", maxEnvBackups)
	}
	return backup, nil
}
