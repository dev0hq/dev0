package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReportFatalStartupErrorWritesLog(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("APPDATA", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("HOME", tmp)
	t.Setenv("DEV0_NO_GUI_DIALOG", "1")

	ReportFatalStartupError("Failed to initialize dev0", errors.New("boom: test failure"))

	logPath := filepath.Join(tmp, "dev0", "logs", "startup-error.log")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		// On macOS ResolvePaths may use Library/Application Support/dev0; check cleanly.
		t.Fatalf("expected startup-error.log at %s: %v", logPath, err)
	}
	got := string(raw)
	if !strings.Contains(got, "Failed to initialize dev0") || !strings.Contains(got, "boom: test failure") {
		t.Fatalf("unexpected startup-error.log content: %q", got)
	}
}
