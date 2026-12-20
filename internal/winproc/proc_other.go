//go:build !windows

package winproc

import (
	"os/exec"
	"syscall"
)

// SendGracefulStop sends SIGTERM to cmd on non-Windows platforms and reports whether a signal was sent.
func SendGracefulStop(cmd *exec.Cmd) bool {
	if cmd == nil || cmd.Process == nil {
		return false
	}
	return cmd.Process.Signal(syscall.SIGTERM) == nil
}

// ConfigureHiddenWindow is a no-op on non-Windows platforms.
func ConfigureHiddenWindow(_ *exec.Cmd) {}

// ConfigureHiddenProcessGroup is a no-op on non-Windows platforms.
func ConfigureHiddenProcessGroup(_ *exec.Cmd) {}

// JobObject is a no-op placeholder on non-Windows platforms.
type JobObject struct{}

// NewJobObject returns a no-op JobObject on non-Windows platforms.
func NewJobObject() (*JobObject, error) { return &JobObject{}, nil }

// Assign is a no-op on non-Windows platforms.
func (j *JobObject) Assign(_ *exec.Cmd) error { return nil }

// Close is a no-op on non-Windows platforms.
func (j *JobObject) Close() error { return nil }
