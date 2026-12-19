//go:build windows

package vhosts

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	trustCATimeout        = 60 * time.Second
	elevatedHelperTimeout = 60 * time.Second
	seeMaskNoCloseProcess = 0x00000040
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = shell32.NewProc("ShellExecuteExW")
)

type shellExecuteInfoW struct {
	cbSize       uint32
	fMask        uint32
	hwnd         uintptr
	lpVerb       *uint16
	lpFile       *uint16
	lpParameters *uint16
	lpDirectory  *uint16
	nShow        int32
	hInstApp     uintptr
	lpIDList     uintptr
	lpClass      *uint16
	hkeyClass    uintptr
	dwHotKey     uint32
	hIcon        uintptr
	hProcess     windows.Handle
}

func windowsSystemDir() string {
	if sysWinDir, err := windows.GetSystemWindowsDirectory(); err == nil && strings.TrimSpace(sysWinDir) != "" {
		return sysWinDir
	}
	return `C:\Windows`
}

func defaultWindowsHostsPath() string {
	return filepath.Join(windowsSystemDir(), "System32", "drivers", "etc", "hosts")
}

// RunElevatedHelper invokes the current dev0.exe with a single-purpose elevated flag
// (--sync-hosts or --trust-ca) via UAC runas prompt so the main GUI never runs as admin,
// and waits for completion before returning its exit status.
func RunElevatedHelper(flag, arg string) error {
	trimmedFlag := strings.TrimSpace(flag)
	var showCmd int32
	switch trimmedFlag {
	case "--sync-hosts":
		// Only hide non-interactive --sync-hosts.
		showCmd = windows.SW_HIDE
	case "--trust-ca":
		// Interactive --trust-ca displays certutil's modal confirmation dialog.
		showCmd = windows.SW_SHOWNORMAL
	default:
		return fmt.Errorf("unsupported elevated helper flag %q", flag)
	}
	if strings.TrimSpace(arg) == "" {
		return fmt.Errorf("elevated helper flag %s requires an argument", trimmedFlag)
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate executable: %w", err)
	}
	verb, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return fmt.Errorf("encode verb: %w", err)
	}
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return fmt.Errorf("encode executable path: %w", err)
	}
	paramsStr := trimmedFlag + " " + windows.EscapeArg(arg)
	params, err := windows.UTF16PtrFromString(paramsStr)
	if err != nil {
		return fmt.Errorf("encode helper args: %w", err)
	}
	dir, err := windows.UTF16PtrFromString(filepath.Dir(exe))
	if err != nil {
		return fmt.Errorf("encode working dir: %w", err)
	}

	sei := shellExecuteInfoW{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verb,
		lpFile:       file,
		lpParameters: params,
		lpDirectory:  dir,
		nShow:        showCmd,
	}
	r1, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r1 == 0 {
		return fmt.Errorf("UAC launch failed: %w", callErr)
	}
	if sei.hProcess == 0 {
		return fmt.Errorf("elevated helper %s did not return a process handle", trimmedFlag)
	}
	defer func() { _ = windows.CloseHandle(sei.hProcess) }()

	waitRes, err := windows.WaitForSingleObject(sei.hProcess, uint32(elevatedHelperTimeout/time.Millisecond))
	if err != nil {
		return fmt.Errorf("wait for elevated helper %s: %w", trimmedFlag, err)
	}
	if waitRes == uint32(windows.WAIT_TIMEOUT) {
		return fmt.Errorf("elevated helper %s timed out after %s", trimmedFlag, elevatedHelperTimeout)
	}
	if waitRes != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("wait for elevated helper %s returned unexpected status %d", trimmedFlag, waitRes)
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(sei.hProcess, &exitCode); err != nil {
		return fmt.Errorf("read exit code for elevated helper %s: %w", trimmedFlag, err)
	}
	if exitCode != 0 {
		return fmt.Errorf("elevated helper %s exited with code %d", trimmedFlag, exitCode)
	}
	return nil
}

// TrustLocalCA installs the generated Root CA into the current user's Windows Root certificate store.
func TrustLocalCA(caCertPath string) error {
	cleanPath := strings.TrimSpace(caCertPath)
	if cleanPath == "" {
		return fmt.Errorf("CA certificate path is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), trustCATimeout)
	defer cancel()
	certutilPath := filepath.Join(windowsSystemDir(), "System32", "certutil.exe")
	cmd := exec.CommandContext(ctx, certutilPath, "-user", "-addstore", "Root", filepath.Clean(cleanPath))
	cmd.WaitDelay = cmdWaitDelay
	// Do NOT hide the window: certutil presents a modal confirmation dialog to the user.
	out := winproc.NewCappedBuffer(maxCertutilOutBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(formatCmdOutput(out.Bytes(), out.Truncated(), "[output truncated]"))
		return fmt.Errorf("certutil failed: %s (%w)", msg, err)
	}
	return nil
}
