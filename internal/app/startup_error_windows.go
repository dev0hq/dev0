//go:build windows

package app

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

const mbIconError = 0x00000010

var (
	user32DLL   = syscall.NewLazyDLL("user32.dll")
	messageBoxW = user32DLL.NewProc("MessageBoxW")
)

// ReportFatalStartupError logs a fatal GUI startup error to stderr and <BaseDir>/logs/startup-error.log,
// and displays a native Windows error dialog so -H windowsgui builds never fail silently.
func ReportFatalStartupError(title string, err error) {
	if title == "" {
		title = "dev0"
	}
	msg := "Unknown startup error"
	if err != nil {
		msg = err.Error()
	}
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg)

	logPath := ""
	if paths, pErr := config.ResolvePaths(""); pErr == nil {
		_ = os.MkdirAll(paths.LogsDir, 0o700)
		target := filepath.Join(paths.LogsDir, "startup-error.log")
		content := fmt.Sprintf("[%s] %s: %s\n", time.Now().Format(time.RFC3339), title, msg)
		if wErr := fsutil.WriteAtomicTemp(paths.LogsDir, "startup-err-*.tmp", target, []byte(content), 0o600); wErr == nil {
			logPath = target
		}
	}

	if os.Getenv("DEV0_NO_GUI_DIALOG") == "1" {
		return
	}
	body := msg
	if logPath != "" {
		body = fmt.Sprintf("%s\n\nDetails written to:\n%s", msg, logPath)
	}
	tPtr, tErr := syscall.UTF16PtrFromString(title)
	bPtr, bErr := syscall.UTF16PtrFromString(body)
	if tErr == nil && bErr == nil {
		_, _, _ = messageBoxW.Call(0, uintptr(unsafe.Pointer(bPtr)), uintptr(unsafe.Pointer(tPtr)), uintptr(mbIconError))
	}
}
