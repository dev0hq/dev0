//go:build windows

package doctor

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func systemCertutilExe() string {
	if sysDir, err := windows.GetSystemWindowsDirectory(); err == nil && sysDir != "" {
		return filepath.Join(sysDir, "System32", "certutil.exe")
	}
	return `C:\Windows\System32\certutil.exe`
}
