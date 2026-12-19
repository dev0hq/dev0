//go:build windows

package ports

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func systemExe(name string) string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", name)
	}
	return filepath.Join(`C:\Windows\System32`, name)
}
