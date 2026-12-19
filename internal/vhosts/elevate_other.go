//go:build !windows

package vhosts

import (
	"errors"
	"os"
	"path/filepath"
)

func defaultWindowsHostsPath() string {
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	return filepath.Join(sysRoot, "System32", "drivers", "etc", "hosts")
}

func RunElevatedHelper(_, _ string) error {
	return errors.New("elevated helper only implemented on Windows")
}

func TrustLocalCA(_ string) error {
	return errors.New("certificate trust store helper only implemented on Windows")
}
