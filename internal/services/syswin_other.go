//go:build !windows

package services

import "os"

func systemCmdExe() string {
	if _, err := os.Stat("/bin/sh"); err == nil {
		return "/bin/sh"
	}
	return "sh"
}

func systemCmdFlag() string {
	return "-c"
}
