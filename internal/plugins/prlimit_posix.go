//go:build !windows && !linux

package plugins

import "os/exec"

// applyChildPrlimit is a no-op on non-Linux POSIX targets (e.g. macOS) where SYS_PRLIMIT64
// is unavailable; plugins invoke ApplySelfRLimitFromEnv on startup for best-effort caps.
func applyChildPrlimit(_ int, _ SandboxLimits) error { return nil }

// applyLinuxNoNewPrivsWrapper is a no-op on non-Linux POSIX targets.
func applyLinuxNoNewPrivsWrapper(_ *exec.Cmd) {}

// applySelfNoNewPrivs is a no-op on non-Linux POSIX targets.
func applySelfNoNewPrivs() error { return nil }
