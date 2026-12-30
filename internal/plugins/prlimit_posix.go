//go:build !windows && !linux

package plugins

// applyChildPrlimit is a no-op on non-Linux POSIX targets (e.g. macOS) where SYS_PRLIMIT64
// is unavailable; plugins invoke ApplySelfRLimitFromEnv on startup for best-effort caps.
func applyChildPrlimit(_ int, _ SandboxLimits) {}

// applySelfNoNewPrivs is a no-op on non-Linux POSIX targets.
func applySelfNoNewPrivs() error { return nil }
