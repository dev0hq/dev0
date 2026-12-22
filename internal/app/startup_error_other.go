//go:build !windows

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

// ReportFatalStartupError logs a fatal GUI startup error to stderr and <BaseDir>/logs/startup-error.log.
func ReportFatalStartupError(title string, err error) {
	if title == "" {
		title = "dev0"
	}
	msg := "Unknown startup error"
	if err != nil {
		msg = err.Error()
	}
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg)

	if paths, pErr := config.ResolvePaths(""); pErr == nil {
		_ = os.MkdirAll(paths.LogsDir, 0o700)
		target := filepath.Join(paths.LogsDir, "startup-error.log")
		content := fmt.Sprintf("[%s] %s: %s\n", time.Now().Format(time.RFC3339), title, msg)
		_ = fsutil.WriteAtomicTemp(paths.LogsDir, "startup-err-*.tmp", target, []byte(content), 0o600)
	}
}
