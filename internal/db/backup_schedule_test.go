package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

type memSecretStore map[string]string

func (m memSecretStore) Set(k, v string) error { m[k] = v; return nil }
func (m memSecretStore) Get(k string) (string, error) {
	v, ok := m[k]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}
func (m memSecretStore) Delete(k string) error { delete(m, k); return nil }

func TestValidateAndDueBackupScheduleCron(t *testing.T) {
	for _, expr := range []string{"@hourly", "hourly", "@daily", "@weekly", "0 2 * * *", "*/15 0-6 * * 1-5"} {
		if err := ValidateBackupScheduleCron(expr); err != nil {
			t.Fatalf("expected valid cron %q, got %v", expr, err)
		}
	}
	for _, bad := range []string{"", "0 2 * *", "61 2 * * *", "0 25 * * *", "invalid"} {
		if err := ValidateBackupScheduleCron(bad); err == nil {
			t.Fatalf("expected error for invalid cron %q", bad)
		}
	}

	now := time.Date(2026, 5, 1, 2, 0, 10, 0, time.UTC)
	sched := store.DBBackupSchedule{Enabled: true, Cron: "0 2 * * *"}
	if !IsBackupScheduleDue(sched, now) {
		t.Fatal("expected cron 0 2 * * * to be due at 02:00 UTC")
	}
	sched.LastRunAt = now.Format(time.RFC3339)
	if IsBackupScheduleDue(sched, now.Add(20*time.Second)) {
		t.Fatal("expected cron not to re-fire in the same minute")
	}
	sched.Enabled = false
	if IsBackupScheduleDue(sched, now.Add(24*time.Hour)) {
		t.Fatal("expected disabled schedule never due")
	}
}

func TestRunScheduledEncryptedBackupAndPrune(t *testing.T) {
	dir := t.TempDir()
	bakDir := filepath.Join(dir, "backups")
	conn := store.DBConnection{ID: "bs-1", Label: "Billing DB", Engine: "sqlite", FilePath: filepath.Join(dir, "billing.sqlite")}
	mgr := NewManager(nil)
	t.Cleanup(mgr.ClosePools)

	if _, err := mgr.RunQuery("", conn, "", `CREATE TABLE notes (id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes (id, body) VALUES (1, 'hello encrypted backup');`, false, 10, 0); err != nil {
		t.Fatalf("seed: %v", err)
	}

	secrets := memSecretStore{"bakpass_1": "super-secret-passphrase-!"}

	// Fail closed when keyring ref is missing or secret absent.
	if _, err := RunScheduledEncryptedBackup(context.Background(), mgr, conn, "", store.DBBackupSchedule{
		ID: "s1", BackupDir: bakDir, Retention: 2,
	}, secrets); err == nil {
		t.Fatal("expected error for empty passphraseRef")
	}
	if _, err := RunScheduledEncryptedBackup(context.Background(), mgr, conn, "", store.DBBackupSchedule{
		ID: "s1", BackupDir: bakDir, Retention: 2, PassphraseRef: "missing_ref",
	}, secrets); err == nil {
		t.Fatal("expected error for missing keyring secret")
	}

	sched := store.DBBackupSchedule{
		ID:            "sched_1",
		ConnectionID:  conn.ID,
		Label:         "Nightly",
		Cron:          "@daily",
		BackupDir:     bakDir,
		Retention:     2,
		PassphraseRef: "bakpass_1",
		Enabled:       true,
	}

	var last ScheduledBackupRunResult
	for i := 0; i < 3; i++ {
		res, err := RunScheduledEncryptedBackup(context.Background(), mgr, conn, "", sched, secrets)
		if err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		if !strings.HasSuffix(res.FileName, ".sql.gz.enc") {
			t.Fatalf("expected .sql.gz.enc suffix, got %q", res.FileName)
		}
		last = res
		time.Sleep(15 * time.Millisecond)
	}

	// Retention=2 must keep only 2 files matching prefix.
	matches, err := filepath.Glob(filepath.Join(bakDir, EncryptedBackupPrefix(conn.Label)+"*.sql.gz.enc"))
	if err != nil {
		t.Fatalf("glob backups: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected retention to keep 2 encrypted backups, got %d (%v)", len(matches), matches)
	}

	// Decrypt and decompress latest file to confirm valid DEV0ENC1 payload.
	gzBytes, err := ReadEncryptedBackupFile(last.OutPath, secrets["bakpass_1"])
	if err != nil {
		t.Fatalf("ReadEncryptedBackupFile: %v", err)
	}
	gzr, err := gzip.NewReader(bytes.NewReader(gzBytes))
	if err != nil {
		t.Fatalf("gzip.NewReader: %v", err)
	}
	defer func() { _ = gzr.Close() }()
	sqlBytes, err := io.ReadAll(gzr)
	if err != nil {
		t.Fatalf("read sql: %v", err)
	}
	if !strings.Contains(string(sqlBytes), "hello encrypted backup") {
		t.Fatalf("decrypted SQL missing row data: %s", string(sqlBytes))
	}
}
