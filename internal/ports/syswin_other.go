//go:build !windows

package ports

import (
	"errors"
	"strings"
)

var errUnsupportedPlatform = errors.New("unsupported platform")

func systemExe(name string) string {
	return strings.TrimSuffix(name, ".exe")
}

func listeningTCPPortOwners() (map[int]int, error) {
	return nil, errUnsupportedPlatform
}

func lookupProcessNamePlatform(_ int) string {
	return ""
}
