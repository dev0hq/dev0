//go:build !windows

package winproc

import "os/exec"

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
