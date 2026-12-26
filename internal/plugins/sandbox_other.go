//go:build !windows

package plugins

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// DefaultPluginMemoryCapBytes limits a Tier B plugin process tree to 256 MiB virtual address space (best-effort).
	DefaultPluginMemoryCapBytes uint64 = 256 << 20
	// DefaultPluginMaxProcesses limits concurrent child processes inside a plugin sandbox (best-effort).
	DefaultPluginMaxProcesses uint32 = 8
)

// SandboxLimits configures OS-level memory and process caps for supervised Tier B plugins.
type SandboxLimits struct {
	MemoryLimitBytes uint64
	MaxProcesses     uint32
}

// DefaultSandboxLimits returns safe default resource limits for Tier B plugins.
func DefaultSandboxLimits() SandboxLimits {
	return SandboxLimits{
		MemoryLimitBytes: DefaultPluginMemoryCapBytes,
		MaxProcesses:     DefaultPluginMaxProcesses,
	}
}

// Sandbox applies POSIX process-group isolation and tracks child trees for clean teardown on Close.
type Sandbox struct {
	job    *winproc.JobObject
	limits SandboxLimits
}

// NewSandbox creates a POSIX process-group sandbox enforcing isolated process-group teardown.
func NewSandbox(limits SandboxLimits) (*Sandbox, error) {
	if limits.MemoryLimitBytes == 0 {
		limits.MemoryLimitBytes = DefaultPluginMemoryCapBytes
	}
	if limits.MaxProcesses == 0 {
		limits.MaxProcesses = DefaultPluginMaxProcesses
	}
	job, err := winproc.NewJobObject()
	if err != nil {
		return nil, err
	}
	return &Sandbox{job: job, limits: limits}, nil
}

// ConfigureCmd places cmd into its own POSIX process group so teardown terminates the entire tree.
func (s *Sandbox) ConfigureCmd(cmd *exec.Cmd) {
	winproc.ConfigureHiddenProcessGroup(cmd)
}

// Assign records cmd in the POSIX process-group tracker and applies OS resource caps
// (SYS_PRLIMIT64 on Linux via pure-Go golang.org/x/sys/unix).
func (s *Sandbox) Assign(cmd *exec.Cmd) error {
	if s == nil || s.job == nil {
		return nil
	}
	if err := s.job.Assign(cmd); err != nil {
		return err
	}
	if cmd != nil && cmd.Process != nil && cmd.Process.Pid > 0 {
		applyChildPrlimit(cmd.Process.Pid, s.limits)
	}
	return nil
}

// Limits returns the configured resource caps for this sandbox.
func (s *Sandbox) Limits() SandboxLimits {
	if s == nil {
		return DefaultSandboxLimits()
	}
	return s.limits
}

// Close terminates the isolated process group cleanly.
func (s *Sandbox) Close() error {
	if s == nil || s.job == nil {
		return nil
	}
	return s.job.Close()
}

// ApplySelfRLimitBestEffort applies a best-effort POSIX RLIMIT_DATA memory cap to the current process
// (usable by plugin worker shims on Linux/macOS; failures are non-fatal).
func ApplySelfRLimitBestEffort(limits SandboxLimits) error {
	if limits.MemoryLimitBytes == 0 {
		limits.MemoryLimitBytes = DefaultPluginMemoryCapBytes
	}
	var cur syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &cur); err != nil {
		return err
	}
	next := cur
	if next.Cur == 0 || limits.MemoryLimitBytes < next.Cur {
		next.Cur = limits.MemoryLimitBytes
	}
	if next.Max != 0 && next.Cur > next.Max {
		next.Cur = next.Max
	}
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &next)
}

// ApplySelfRLimitFromEnv invokes ApplySelfRLimitBestEffort when executing inside a plugin worker
// process (DEV0_PLUGIN=1), reading caps injected by Supervisor.Start. It is a safe no-op for hosts.
func ApplySelfRLimitFromEnv() error {
	if strings.TrimSpace(os.Getenv("DEV0_PLUGIN")) != "1" {
		return nil
	}
	limits := DefaultSandboxLimits()
	if raw := strings.TrimSpace(os.Getenv("DEV0_PLUGIN_MEMORY_LIMIT_BYTES")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil && parsed > 0 {
			limits.MemoryLimitBytes = parsed
		}
	}
	if raw := strings.TrimSpace(os.Getenv("DEV0_PLUGIN_MAX_PROCESSES")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 32); err == nil && parsed > 0 {
			limits.MaxProcesses = uint32(parsed)
		}
	}
	return ApplySelfRLimitBestEffort(limits)
}
