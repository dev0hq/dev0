//go:build windows

package services

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func systemCmdExe() string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", "cmd.exe")
	}
	return `C:\Windows\System32\cmd.exe`
}

func systemCmdFlag() string {
	return "/C"
}
