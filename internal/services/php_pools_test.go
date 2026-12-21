package services

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

func TestPHPPoolValidationAndListing(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if _, err := mgr.StartPHPPool("", "php-cgi.exe", 9080); err == nil {
		t.Fatalf("expected error for empty version")
	}
	if _, err := mgr.StartPHPPool("8.3", "php-cgi.exe", 80); err == nil {
		t.Fatalf("expected error for privileged port < 1024")
	}
	if _, err := mgr.StartPHPPool("8.3", `\\evil\share\php-cgi.exe`, 9080); err == nil {
		t.Fatalf("expected error for UNC path")
	}
	fakeMissing := filepath.Join(dir, "missing-php-cgi.exe")
	if _, err := mgr.StartPHPPool("8.3", fakeMissing, 9080); err == nil {
		t.Fatalf("expected error for missing executable")
	}

	specs := []PHPPoolSpec{
		{Version: "8.3", CGIExe: filepath.Join(dir, "php83.exe"), Port: 9083, SiteCount: 2},
		{Version: "8.2", CGIExe: "", Port: 9082, SiteCount: 0},
	}
	if err := os.WriteFile(specs[0].CGIExe, []byte("stub"), 0o644); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	pools := mgr.ListPHPPools(specs)
	if len(pools) != 2 {
		t.Fatalf("expected 2 pools, got %d", len(pools))
	}
	if pools[0].Version != "8.2" || pools[0].Status != "missing" {
		t.Fatalf("unexpected pool[0]: %+v", pools[0])
	}
	if pools[1].Version != "8.3" || pools[1].Status != "stopped" || pools[1].SiteCount != 2 {
		t.Fatalf("unexpected pool[1]: %+v", pools[1])
	}
}

func TestRotateServiceLogWithKeep(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "nginx.log")
	payload := make([]byte, 1024)
	for i := range payload {
		payload[i] = 'a'
	}
	for i := 0; i < 4; i++ {
		if err := os.WriteFile(logPath, payload, 0o644); err != nil {
			t.Fatalf("write log: %v", err)
		}
		f, err := openServiceLogWithRotation(logPath, 512, 2)
		if err != nil {
			t.Fatalf("openServiceLogWithRotation: %v", err)
		}
		_ = f.Close()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	baks := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".log" {
			baks++
		}
	}
	if baks > 2 {
		t.Fatalf("expected at most 2 rotated backups, found %d", baks)
	}
}

func TestStopPHPPoolClearsStaleError(t *testing.T) {
	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	mgr.mu.Lock()
	mgr.poolErrs["8.3"] = "stale start error"
	mgr.phpPools["8.3"] = &procEntry{port: 9083}
	mgr.mu.Unlock()

	if err := mgr.StopPHPPool("8.3"); err != nil {
		t.Fatalf("StopPHPPool: %v", err)
	}
	mgr.mu.RLock()
	gotErr := mgr.poolErrs["8.3"]
	mgr.mu.RUnlock()
	if gotErr != "" {
		t.Fatalf("expected stale pool error cleared, got %q", gotErr)
	}
}

func TestPHPPoolEnvSetsUnlimitedMaxRequests(t *testing.T) {
	got := phpPoolEnv([]string{"PATH=/usr/bin", "PHP_FCGI_MAX_REQUESTS=500"})
	count := 0
	for _, kv := range got {
		if strings.HasPrefix(strings.ToUpper(kv), "PHP_FCGI_MAX_REQUESTS=") {
			count++
			if kv != "PHP_FCGI_MAX_REQUESTS=0" {
				t.Fatalf("expected PHP_FCGI_MAX_REQUESTS=0, got %q", kv)
			}
		}
	}
	if count != 1 {
		t.Fatalf("expected exactly 1 PHP_FCGI_MAX_REQUESTS entry, got %d (%v)", count, got)
	}

	added := phpPoolEnv([]string{"PATH=/usr/bin"})
	found := false
	for _, kv := range added {
		if kv == "PHP_FCGI_MAX_REQUESTS=0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected PHP_FCGI_MAX_REQUESTS=0 appended, got %v", added)
	}
}

func TestPHPPoolAutoRestartBoundedAndStopCancels(t *testing.T) {
	prevBackoff := restartBackoffBase
	restartBackoffBase = 5 * time.Millisecond
	t.Cleanup(func() { restartBackoffBase = prevBackoff })

	dir := t.TempDir()
	paths := config.Paths{
		BaseDir:     dir,
		LogsDir:     filepath.Join(dir, "logs"),
		RuntimesDir: filepath.Join(dir, "runtimes"),
	}
	if err := os.MkdirAll(paths.LogsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(paths, "127.0.0.1", nil, nil)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	// os.Args[0] (the Go test binary) exits non-zero immediately when given "-b 127.0.0.1:...".
	exePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	events := make(chan string, 32)
	mgr.SetOnStateChange(func(id, event, _ string) {
		if id == "php:8.4" {
			events <- event
		}
	})

	if _, err := mgr.StartPHPPool("8.4", exePath, 49284); err != nil {
		t.Fatalf("StartPHPPool: %v", err)
	}

	deadline := time.After(5 * time.Second)
	restarts := 0
	exhausted := false
	for !exhausted {
		select {
		case ev := <-events:
			if ev == "restarted" {
				restarts++
			}
			if ev == "restart-exhausted" {
				exhausted = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for PHP pool restart-exhausted (restarts=%d)", restarts)
		}
	}
	if restarts != maxAutoRestarts {
		t.Fatalf("expected %d auto-restarts before exhaustion, got %d", maxAutoRestarts, restarts)
	}

	// Verify StopPHPPool clears error and prevents any further restarts.
	if err := mgr.StopPHPPool("8.4"); err != nil {
		t.Fatalf("StopPHPPool: %v", err)
	}
	mgr.mu.RLock()
	gotErr := mgr.poolErrs["8.4"]
	mgr.mu.RUnlock()
	if gotErr != "" {
		t.Fatalf("expected StopPHPPool to clear poolErrs, got %q", gotErr)
	}
}
