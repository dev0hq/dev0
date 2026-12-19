package app

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var criticalOps atomic.Int32

// BeginCriticalOp marks an in-flight destructive/long-running operation (e.g., DB dump/import)
// so ShouldQuit can warn or defer exit.
func BeginCriticalOp() func() {
	criticalOps.Add(1)
	var done atomic.Bool
	return func() {
		if done.CompareAndSwap(false, true) {
			criticalOps.Add(-1)
		}
	}
}

// HasCriticalOps reports whether any critical background task is currently active.
func HasCriticalOps() bool {
	return criticalOps.Load() > 0
}

type ringLogHandler struct {
	appFn func() *App
	level slog.Level
}

func (h *ringLogHandler) Enabled(_ context.Context, lvl slog.Level) bool {
	return lvl >= h.level
}

func (h *ringLogHandler) Handle(_ context.Context, r slog.Record) error {
	a := h.appFn()
	if a == nil || a.logBuf == nil {
		return nil
	}
	lvl := "info"
	switch {
	case r.Level >= slog.LevelError:
		lvl = "err"
	case r.Level >= slog.LevelWarn:
		lvl = "warn"
	case r.Level <= slog.LevelDebug:
		lvl = "debug"
	}
	a.logBuf.Append("wails", lvl, r.Message)
	return nil
}

func (h *ringLogHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *ringLogHandler) WithGroup(_ string) slog.Handler      { return h }

// NewWailsLogger creates an slog.Logger that forwards Wails v3 framework messages into dev0's RingBuffer.
func NewWailsLogger(appFn func() *App) *slog.Logger {
	return slog.New(&ringLogHandler{appFn: appFn, level: slog.LevelWarn})
}

// WriteCrashReport appends a redacted panic trace under %AppData%\dev0\logs\crash.log.
func WriteCrashReport(details *application.PanicDetails) {
	if details == nil {
		return
	}
	paths, err := config.ResolvePaths("")
	if err != nil {
		return
	}
	if err := os.MkdirAll(paths.LogsDir, 0o755); err != nil {
		return
	}
	logPath := filepath.Join(paths.LogsDir, "crash.log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	entry := fmt.Sprintf("\n[%s] panic: %v\n%s\n", time.Now().Format(time.RFC3339), details.Error, store.Redact(details.StackTrace))
	_, _ = f.WriteString(entry)
}
