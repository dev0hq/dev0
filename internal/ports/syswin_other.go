//go:build !windows

package ports

import "strings"

func systemExe(name string) string {
	return strings.TrimSuffix(name, ".exe")
}
