package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

// BackupInfo describes a saved local database snapshot file.
type BackupInfo struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	CreatedAt string `json:"createdAt"`
}

const defaultBackupKeep = 10

// SnapshotSQLite creates a consistent online backup of a local SQLite database using VACUUM INTO.
func SnapshotSQLite(conn store.DBConnection, backupsDir string) (BackupInfo, error) {
	return SnapshotSQLiteWithRetention(conn, backupsDir, defaultBackupKeep)
}

// SnapshotSQLiteWithRetention creates a consistent online backup of a local SQLite database
// using VACUUM INTO and prunes snapshots beyond keepCount.
func SnapshotSQLiteWithRetention(conn store.DBConnection, backupsDir string, keepCount int) (BackupInfo, error) {
	if strings.ToLower(conn.Engine) != "sqlite" {
		return BackupInfo{}, fmt.Errorf("direct file snapshot supports sqlite; use CSV/JSON export or mysqldump/pg_dump for %s", conn.Engine)
	}
	if strings.TrimSpace(conn.FilePath) == "" {
		return BackupInfo{}, fmt.Errorf("SQLite connection requires filePath")
	}
	if err := verifyRegularFileNoSymlink(conn.FilePath); err != nil {
		return BackupInfo{}, fmt.Errorf("invalid sqlite source file: %w", err)
	}
	if err := os.MkdirAll(backupsDir, 0o755); err != nil {
		return BackupInfo{}, err
	}
	if keepCount < 1 {
		keepCount = defaultBackupKeep
	}
	name := fmt.Sprintf("%s-%s.sqlite.bak", sanitizeFile(conn.Label), time.Now().Format("20060102-150405"))
	dst := filepath.Join(backupsDir, name)
	if err := vacuumSQLiteInto(conn.FilePath, dst); err != nil {
		return BackupInfo{}, err
	}
	info, err := os.Stat(dst)
	if err != nil {
		return BackupInfo{}, err
	}
	_, _ = PruneBackups(backupsDir, keepCount)
	return BackupInfo{Name: name, Path: dst, Size: info.Size(), CreatedAt: info.ModTime().Format(time.RFC3339)}, nil
}

func vacuumSQLiteInto(srcPath, dstPath string) error {
	dsn, err := buildSQLiteURI(srcPath, false)
	if err != nil {
		return err
	}
	handle, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open sqlite for snapshot: %w", err)
	}
	handle.SetMaxOpenConns(1)
	defer func() { _ = handle.Close() }()

	randBuf := make([]byte, 8)
	if _, err := rand.Read(randBuf); err != nil {
		return fmt.Errorf("generate snapshot temp name: %w", err)
	}
	tmpPath := filepath.Join(filepath.Dir(dstPath), ".bak-"+hex.EncodeToString(randBuf)+".sqlite.tmp")
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if _, err := handle.ExecContext(ctx, "VACUUM INTO ?", tmpPath); err != nil {
		return fmt.Errorf("vacuum sqlite snapshot: %w", err)
	}
	if err := handle.Close(); err != nil {
		return fmt.Errorf("close sqlite snapshot source: %w", err)
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return fmt.Errorf("commit sqlite snapshot: %w", err)
	}
	cleanup = false
	return nil
}

func verifyRegularFileNoSymlink(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink %q", path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing non-regular file %q", path)
	}
	return nil
}

func removeSQLiteSidecars(dbPath string) {
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(dbPath + suffix)
	}
}

func restoreSQLiteVerified(conn store.DBConnection, backupPath string) error {
	if strings.ToLower(conn.Engine) != "sqlite" {
		return fmt.Errorf("direct file restore supports sqlite only")
	}
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(conn.FilePath) == "" {
		return fmt.Errorf("SQLite connection requires filePath")
	}
	if err := verifyRegularFileNoSymlink(backupPath); err != nil {
		return fmt.Errorf("invalid backup file: %w", err)
	}
	targetInfo, err := os.Lstat(conn.FilePath)
	if err == nil {
		if targetInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to restore onto symlink %q", conn.FilePath)
		}
		if !targetInfo.Mode().IsRegular() {
			return fmt.Errorf("refusing to restore onto non-regular file %q", conn.FilePath)
		}
		if err := copyFile(conn.FilePath, conn.FilePath+".pre-restore.bak"); err != nil {
			return fmt.Errorf("pre-restore backup failed (aborting restore): %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat target sqlite file: %w", err)
	}
	if err := copyFile(backupPath, conn.FilePath); err != nil {
		return err
	}
	removeSQLiteSidecars(conn.FilePath)
	return nil
}

// RestoreSQLiteFromDir restores backupPath only when it resolves inside backupsDir (rejecting symlinks and traversal).
func RestoreSQLiteFromDir(conn store.DBConnection, backupPath, backupsDir string) error {
	if strings.ToLower(conn.Engine) != "sqlite" {
		return fmt.Errorf("direct file restore supports sqlite only")
	}
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(backupsDir) == "" || strings.TrimSpace(backupPath) == "" {
		return fmt.Errorf("backupPath and backupsDir are required")
	}
	if err := verifyRegularFileNoSymlink(backupPath); err != nil {
		return fmt.Errorf("invalid backup file: %w", err)
	}
	absDir, err := filepath.Abs(backupsDir)
	if err != nil {
		return fmt.Errorf("resolve backups dir: %w", err)
	}
	canonDir, err := filepath.EvalSymlinks(absDir)
	if err != nil {
		return fmt.Errorf("canonicalize backups dir: %w", err)
	}
	absBackup, err := filepath.Abs(backupPath)
	if err != nil {
		return fmt.Errorf("resolve backup path: %w", err)
	}
	canonBackup, err := filepath.EvalSymlinks(absBackup)
	if err != nil {
		return fmt.Errorf("canonicalize backup path: %w", err)
	}
	rel, err := filepath.Rel(canonDir, canonBackup)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("backup path %q is outside allowed backups directory", backupPath)
	}
	return restoreSQLiteVerified(conn, canonBackup)
}

func isBackupExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".bak", ".sql", ".gz", ".dump", ".sqlite", ".db", ".enc":
		return true
	default:
		return false
	}
}

// ListBackups lists saved snapshot files newest first.
func ListBackups(backupsDir string) ([]BackupInfo, error) {
	entries, err := os.ReadDir(backupsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []BackupInfo{}, nil
		}
		return nil, err
	}
	type rankedBackup struct {
		info    BackupInfo
		modTime time.Time
	}
	ranked := make([]rankedBackup, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !isBackupExt(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		ranked = append(ranked, rankedBackup{
			info: BackupInfo{
				Name:      e.Name(),
				Path:      filepath.Join(backupsDir, e.Name()),
				Size:      info.Size(),
				CreatedAt: info.ModTime().Format(time.RFC3339),
			},
			modTime: info.ModTime(),
		})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].modTime.Equal(ranked[j].modTime) {
			return ranked[i].info.Name > ranked[j].info.Name
		}
		return ranked[i].modTime.After(ranked[j].modTime)
	})
	out := make([]BackupInfo, len(ranked))
	for i := range ranked {
		out[i] = ranked[i].info
	}
	return out, nil
}

// PruneBackups deletes oldest snapshots beyond keepCount.
func PruneBackups(backupsDir string, keepCount int) (int, error) {
	if keepCount < 1 {
		keepCount = 1
	}
	list, err := ListBackups(backupsDir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for i := keepCount; i < len(list); i++ {
		if err := os.Remove(list[i].Path); err == nil {
			removed++
		}
	}
	return removed, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(dst), ".bak-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := out.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func sanitizeFile(s string) string {
	r := strings.NewReplacer(" ", "-", "/", "-", "\\", "-", ":", "-")
	clean := strings.Trim(strings.ToLower(r.Replace(s)), "-")
	if clean == "" {
		return "db"
	}
	return clean
}
