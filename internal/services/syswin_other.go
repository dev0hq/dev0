//go:build !windows

package services

func systemCmdExe() string {
	return "cmd.exe"
}
