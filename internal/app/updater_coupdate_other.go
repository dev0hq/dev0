//go:build !windows

package app

import (
	"errors"
	"os"
	"syscall"
)

// isProcessAlive reports whether pid refers to a currently running process on POSIX systems.
func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = proc.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}
