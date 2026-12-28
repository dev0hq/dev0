package db

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	defaultSchedRetention = 7
	maxSchedRetention     = 365
)

// ScheduledBackupRunResult reports the outcome of one encrypted DEV0ENC2 scheduled backup.
// It never contains plaintext passphrases or DB credentials.
type ScheduledBackupRunResult struct {
	ScheduleID string `json:"scheduleId"`
	OutPath    string `json:"outPath"`
	FileName   string `json:"fileName"`
	Rows       int64  `json:"rows"`
	Bytes      int64  `json:"bytes"`
	DurationMs int64  `json:"durationMs"`
	ExecutedAt string `json:"executedAt"`
}

// EncryptedBackupPrefix returns the filename prefix isolating one connection's scheduled backups for pruning.
func EncryptedBackupPrefix(connLabel string) string {
	return sanitizeBackupName(connLabel) + "-sched-"
}

// ValidateBackupScheduleCron validates shortcut keywords (@hourly/@daily/@weekly) or a 5-field cron expression.
func ValidateBackupScheduleCron(expr string) error {
	trimmed := strings.ToLower(strings.TrimSpace(expr))
	switch trimmed {
	case "@hourly", "hourly", "@daily", "daily", "@weekly", "weekly":
		return nil
	}
	fields := strings.Fields(trimmed)
	if len(fields) != 5 {
		return fmt.Errorf("invalid cron expression %q (expected @hourly, @daily, @weekly, or 5 fields)", expr)
	}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	names := [5]string{"minute", "hour", "day-of-month", "month", "day-of-week"}
	for i, f := range fields {
		if !validCronField(f, bounds[i][0], bounds[i][1]) {
			return fmt.Errorf("invalid cron %s field %q", names[i], f)
		}
	}
	return nil
}

func validCronField(field string, minVal, maxVal int) bool {
	if field == "*" {
		return true
	}
	span := maxVal - minVal + 1
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		if base, stepStr, hasStep := strings.Cut(part, "/"); hasStep {
			s, err := strconv.Atoi(stepStr)
			if err != nil || s <= 0 || s > span {
				return false
			}
			part = strings.TrimSpace(base)
			if part == "" {
				return false
			}
		}
		if part == "*" {
			continue
		}
		if loStr, hiStr, hasRange := strings.Cut(part, "-"); hasRange {
			lo, err1 := strconv.Atoi(loStr)
			hi, err2 := strconv.Atoi(hiStr)
			if err1 != nil || err2 != nil || lo < minVal || hi > maxVal || lo > hi {
				return false
			}
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < minVal || v > maxVal {
			return false
		}
	}
	return true
}

func matchCronField(field string, val, minVal, maxVal int) bool {
	if field == "*" {
		return val >= minVal && val <= maxVal
	}
	span := maxVal - minVal + 1
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		step := 1
		hasStep := false
		if base, stepStr, hs := strings.Cut(part, "/"); hs {
			hasStep = true
			s, err := strconv.Atoi(stepStr)
			if err != nil || s <= 0 || s > span {
				continue
			}
			step = s
			part = strings.TrimSpace(base)
			if part == "" {
				continue
			}
		}
		if part == "*" {
			if val >= minVal && val <= maxVal && (val-minVal)%step == 0 {
				return true
			}
			continue
		}
		if loStr, hiStr, hasRange := strings.Cut(part, "-"); hasRange {
			lo, err1 := strconv.Atoi(loStr)
			hi, err2 := strconv.Atoi(hiStr)
			if err1 != nil || err2 != nil || lo < minVal || hi > maxVal || lo > hi {
				continue
			}
			if val >= lo && val <= hi && (val-lo)%step == 0 {
				return true
			}
			continue
		}
		v, err := strconv.Atoi(part)
		if err != nil || v < minVal || v > maxVal {
			continue
		}
		if hasStep {
			if (val >= v && val <= maxVal && (val-v)%step == 0) || (maxVal == 7 && v == 7 && val == 0) {
				return true
			}
			continue
		}
		if v == val || (maxVal == 7 && v == 7 && val == 0) {
			return true
		}
	}
	return false
}

// IsBackupScheduleDue reports whether sched should execute at now given its cron expression and LastRunAt.
func IsBackupScheduleDue(sched store.DBBackupSchedule, now time.Time) bool {
	if !sched.Enabled {
		return false
	}
	var lastRun time.Time
	if strings.TrimSpace(sched.LastRunAt) != "" {
		if parsed, err := time.Parse(time.RFC3339, sched.LastRunAt); err == nil {
			lastRun = parsed
		}
	}
	expr := strings.ToLower(strings.TrimSpace(sched.Cron))
	switch expr {
	case "@hourly", "hourly":
		return lastRun.IsZero() || now.Sub(lastRun) >= 59*time.Minute
	case "@daily", "daily":
		return lastRun.IsZero() || now.Sub(lastRun) >= 23*time.Hour
	case "@weekly", "weekly":
		return lastRun.IsZero() || now.Sub(lastRun) >= 6*24*time.Hour+23*time.Hour
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return false
	}
	if !lastRun.IsZero() && now.UTC().Truncate(time.Minute).Equal(lastRun.UTC().Truncate(time.Minute)) {
		return false
	}
	u := now.UTC()
	return matchCronField(fields[0], u.Minute(), 0, 59) &&
		matchCronField(fields[1], u.Hour(), 0, 23) &&
		matchCronField(fields[2], u.Day(), 1, 31) &&
		matchCronField(fields[3], int(u.Month()), 1, 12) &&
		matchCronField(fields[4], int(u.Weekday()), 0, 7)
}

func uniqueEncryptedBackupPath(dir, prefix string, now time.Time) string {
	stamp := now.UTC().Format("20060102-150405")
	base := filepath.Join(dir, fmt.Sprintf("%s%s.sql.gz.enc", prefix, stamp))
	if _, err := os.Stat(base); os.IsNotExist(err) {
		return base
	}
	for i := 1; i < 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s%s-%d.sql.gz.enc", prefix, stamp, i))
		if _, err := os.Stat(cand); os.IsNotExist(err) {
			return cand
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s%s-%d.sql.gz.enc", prefix, stamp, now.UnixNano()))
}

// RunScheduledEncryptedBackup exports a gzipped SQL dump, encrypts it as a streaming DEV0ENC2
// .sql.gz.enc file using the passphrase fetched from the OS keyring reference in sched,
// writes it atomically with 0600 permissions, and prunes older backups for the connection.
func RunScheduledEncryptedBackup(
	ctx context.Context,
	mgr *Manager,
	conn store.DBConnection,
	dbPassword string,
	sched store.DBBackupSchedule,
	secrets store.SecretStore,
) (ScheduledBackupRunResult, error) {
	if mgr == nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("database manager is unavailable")
	}
	if secrets == nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("OS keyring secret store is unavailable")
	}
	if strings.EqualFold(conn.Engine, "redis") {
		return ScheduledBackupRunResult{}, fmt.Errorf("scheduled SQL backup is not supported for redis")
	}
	passRef := strings.TrimSpace(sched.PassphraseRef)
	if passRef == "" {
		return ScheduledBackupRunResult{}, fmt.Errorf("backup schedule is missing OS keyring passphraseRef")
	}
	backupDir := strings.TrimSpace(sched.BackupDir)
	if backupDir == "" || strings.ContainsAny(backupDir, "\x00\r\n") {
		return ScheduledBackupRunResult{}, fmt.Errorf("invalid backup schedule directory")
	}
	if strings.HasPrefix(backupDir, `\\`) || strings.HasPrefix(backupDir, `//`) {
		return ScheduledBackupRunResult{}, fmt.Errorf("refusing UNC backup schedule directory")
	}
	for _, seg := range strings.FieldsFunc(backupDir, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return ScheduledBackupRunResult{}, fmt.Errorf("refusing path traversal in backup schedule directory")
		}
	}
	absBackupDir, err := filepath.Abs(backupDir)
	if err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("invalid backup schedule directory: %w", err)
	}
	if err := rejectSymlinkAncestors(absBackupDir); err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("refusing symlinked backup directory: %w", err)
	}
	backupDir = absBackupDir
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("create backup directory: %w", err)
	}
	if info, err := os.Lstat(backupDir); err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("stat backup directory: %w", err)
	} else if info.Mode()&os.ModeSymlink != 0 {
		return ScheduledBackupRunResult{}, fmt.Errorf("refusing symlinked backup directory")
	} else if !info.IsDir() {
		return ScheduledBackupRunResult{}, fmt.Errorf("backup path is not a directory")
	}

	passphrase, err := secrets.Get(passRef)
	if err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("read backup passphrase from OS keyring (%s): %w", passRef, err)
	}
	if strings.TrimSpace(passphrase) == "" {
		return ScheduledBackupRunResult{}, fmt.Errorf("backup passphrase in OS keyring (%s) is empty", passRef)
	}

	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	tmpFile, err := os.CreateTemp(backupDir, ".dev0-schedstage-*.sql.gz")
	if err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("create staging dump file: %w", err)
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	start := time.Now()
	expRes, err := mgr.ExportSQLAdvanced(runCtx, conn, dbPassword, SQLExportOptions{
		IncludeDropTable:   true,
		IncludeCreateTable: true,
		IncludeData:        true,
		Gzip:               true,
		OutPath:            tmpPath,
	}, nil)
	if err != nil {
		return ScheduledBackupRunResult{}, scrubErrSecret(scrubErrSecret(err, dbPassword), passphrase)
	}

	inFile, err := os.Open(tmpPath)
	if err != nil {
		return ScheduledBackupRunResult{}, fmt.Errorf("open staged gzip dump: %w", err)
	}
	defer func() { _ = inFile.Close() }()

	prefix := EncryptedBackupPrefix(conn.Label)
	now := time.Now().UTC()
	outPath := uniqueEncryptedBackupPath(backupDir, prefix, now)
	if _, err := WriteEncryptedBackupStreamFile(outPath, inFile, passphrase); err != nil {
		return ScheduledBackupRunResult{}, scrubErrSecret(err, passphrase)
	}

	retention := sched.Retention
	if retention <= 0 {
		retention = defaultSchedRetention
	} else if retention > maxSchedRetention {
		retention = maxSchedRetention
	}
	fsutil.PruneBackups(backupDir, prefix, retention)

	var encBytes int64
	if st, serr := os.Stat(outPath); serr == nil {
		encBytes = st.Size()
	}
	return ScheduledBackupRunResult{
		ScheduleID: sched.ID,
		OutPath:    outPath,
		FileName:   filepath.Base(outPath),
		Rows:       expRes.Rows,
		Bytes:      encBytes,
		DurationMs: time.Since(start).Milliseconds(),
		ExecutedAt: now.Format(time.RFC3339),
	}, nil
}
