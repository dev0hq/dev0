package services

import (
	"os"
	"path/filepath"
	"testing"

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
