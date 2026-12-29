//go:build windows

package editors

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

func systemPowerShellExe() string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	}
	return `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
}

// OpenStackShell launches a new visible terminal window with extraPathDirs prepended to PATH.
func OpenStackShell(folderPath string, extraPathDirs []string, extraEnv map[string]string) error {
	raw := strings.TrimSpace(folderPath)
	if raw == "" {
		return fmt.Errorf("folder path cannot be empty")
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, "//") {
		return fmt.Errorf("UNC folder paths are not allowed: %s", folderPath)
	}
	clean := filepath.Clean(raw)
	if strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, "//") {
		return fmt.Errorf("UNC folder paths are not allowed: %s", folderPath)
	}
	if info, err := os.Stat(clean); err != nil || !info.IsDir() {
		return fmt.Errorf("folder not accessible: %s", folderPath)
	}
	env := MergePathEnv(os.Environ(), extraPathDirs)
	for k, v := range extraEnv {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}

	psExe := systemPowerShellExe()
	var cmd *exec.Cmd
	if wt, err := exec.LookPath("wt.exe"); err == nil {
		cmd = exec.CommandContext(context.Background(), wt, "-d", clean, psExe, "-NoExit")
	} else {
		cmd = exec.CommandContext(context.Background(), psExe, "-NoExit")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} // CREATE_NEW_CONSOLE
	}
	cmd.Dir = clean
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}
