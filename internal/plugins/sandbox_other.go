//go:build !windows

package plugins

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// DefaultPluginMemoryCapBytes limits a Tier B plugin process tree to 256 MiB virtual address space (best-effort).
	DefaultPluginMemoryCapBytes uint64 = 256 << 20
	// DefaultPluginMaxProcesses limits concurrent child processes inside a plugin sandbox (best-effort).
	DefaultPluginMaxProcesses uint32 = 8
	// DefaultPluginCPUTimeLimitSec bounds per-process CPU time (RLIMIT_CPU) for supervised Tier B plugins.
	DefaultPluginCPUTimeLimitSec uint64 = 3600
	defaultWatchdogInterval             = 250 * time.Millisecond
	defaultPluginMaxNoFile       uint64 = 1024
)

// SandboxLimits configures OS-level memory, CPU, and process caps for supervised Tier B plugins.
type SandboxLimits struct {
	MemoryLimitBytes uint64
	MaxProcesses     uint32
	CPULimitPercent  uint32 // 1..100 hard cap (enforced natively on Windows Job Objects)
	CPUTimeLimitSec  uint64 // optional per-process CPU time cap in seconds (RLIMIT_CPU)
}

// DefaultSandboxLimits returns safe default resource limits for Tier B plugins.
func DefaultSandboxLimits() SandboxLimits {
	return SandboxLimits{
		MemoryLimitBytes: DefaultPluginMemoryCapBytes,
		MaxProcesses:     DefaultPluginMaxProcesses,
		CPUTimeLimitSec:  DefaultPluginCPUTimeLimitSec,
	}
}

// Sandbox applies POSIX process-group isolation, macOS setrlimit wrapper caps,
// and a process-group watchdog to guarantee clean teardown on Close.
type Sandbox struct {
	mu           sync.Mutex
	job          *winproc.JobObject
	limits       SandboxLimits
	pgid         int
	watchStopCh  chan struct{}
	watchDoneCh  chan struct{}
	watchStopped bool
}

// NewSandbox creates a POSIX process-group sandbox enforcing isolated process-group teardown.
func NewSandbox(limits SandboxLimits) (*Sandbox, error) {
	if limits.MemoryLimitBytes == 0 {
		limits.MemoryLimitBytes = DefaultPluginMemoryCapBytes
	}
	if limits.MaxProcesses == 0 {
		limits.MaxProcesses = DefaultPluginMaxProcesses
	}
	if limits.CPUTimeLimitSec == 0 {
		limits.CPUTimeLimitSec = DefaultPluginCPUTimeLimitSec
	}
	job, err := winproc.NewJobObject()
	if err != nil {
		return nil, err
	}
	return &Sandbox{job: job, limits: limits}, nil
}

// ConfigureCmd places cmd into its own POSIX process group so teardown terminates the entire tree.
// On Linux it wraps execution with `setpriv --no-new-privs --` when available so even uncooperative
// non-Go plugin binaries cannot gain privileges via execve. On macOS (darwin), where SYS_PRLIMIT64
// is unavailable, it wraps cmd in a POSIX sh trampoline setting ulimit core=0, nofile<=1024, and
// best-effort data segment caps before exec-ing the verified binary.
func (s *Sandbox) ConfigureCmd(cmd *exec.Cmd) {
	winproc.ConfigureHiddenProcessGroup(cmd)
	switch runtime.GOOS {
	case "linux":
		applyLinuxNoNewPrivsWrapper(cmd)
	case "darwin":
		applyDarwinRLimitWrapper(cmd, s.Limits())
	}
}

func buildDarwinRLimitScript(limits SandboxLimits) string {
	nofile := defaultPluginMaxNoFile
	parts := []string{
		"ulimit -c 0 2>/dev/null || true",
		fmt.Sprintf("ulimit -n %d 2>/dev/null || true", nofile),
	}
	if limits.MemoryLimitBytes > 0 {
		kib := limits.MemoryLimitBytes / 1024
		if kib > 0 {
			parts = append(parts, fmt.Sprintf("ulimit -d %d 2>/dev/null || true", kib))
		}
	}
	if limits.CPUTimeLimitSec > 0 {
		parts = append(parts, fmt.Sprintf("ulimit -t %d 2>/dev/null || true", limits.CPUTimeLimitSec))
	}
	parts = append(parts, `exec "$@"`)
	return strings.Join(parts, "; ")
}

func applyDarwinRLimitWrapper(cmd *exec.Cmd, limits SandboxLimits) {
	if cmd == nil || cmd.Path == "" || len(cmd.Args) == 0 {
		return
	}
	if cmd.Path == "/bin/sh" && len(cmd.Args) >= 3 && cmd.Args[1] == "-c" && strings.Contains(cmd.Args[2], "ulimit -c 0") {
		return
	}
	origArgs := append([]string(nil), cmd.Args...)
	origArgs[0] = cmd.Path
	script := buildDarwinRLimitScript(limits)
	cmd.Path = "/bin/sh"
	cmd.Args = append([]string{"/bin/sh", "-c", script, "--"}, origArgs...)
}

// Assign records cmd in the POSIX process-group tracker, applies OS resource caps
// (SYS_PRLIMIT64 on Linux via pure-Go golang.org/x/sys/unix), and starts the process-group watchdog.
func (s *Sandbox) Assign(cmd *exec.Cmd) error {
	if s == nil || s.job == nil {
		return nil
	}
	if err := s.job.Assign(cmd); err != nil {
		return err
	}
	if cmd != nil && cmd.Process != nil && cmd.Process.Pid > 0 {
		_ = applyChildPrlimit(cmd.Process.Pid, s.limits)
		s.startWatchdog(cmd.Process.Pid)
	}
	return nil
}

func (s *Sandbox) startWatchdog(pgid int) {
	if pgid <= 0 {
		return
	}
	s.mu.Lock()
	if s.watchStopped || s.watchStopCh != nil {
		s.mu.Unlock()
		return
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	s.pgid = pgid
	s.watchStopCh = stopCh
	s.watchDoneCh = doneCh
	s.mu.Unlock()

	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(defaultWatchdogInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if err := syscall.Kill(-pgid, 0); err != nil {
					// Process group already exited; clear pgid to avoid PID-reuse SIGKILL in Close().
					s.mu.Lock()
					if s.pgid == pgid {
						s.pgid = 0
					}
					s.mu.Unlock()
					return
				}
			}
		}
	}()
}

// Limits returns the configured resource caps for this sandbox.
func (s *Sandbox) Limits() SandboxLimits {
	if s == nil {
		return DefaultSandboxLimits()
	}
	return s.limits
}

// Close stops the process-group watchdog and terminates the isolated process group cleanly.
func (s *Sandbox) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	s.watchStopped = true
	stopCh := s.watchStopCh
	doneCh := s.watchDoneCh
	pgid := s.pgid
	s.pgid = 0
	s.watchStopCh = nil
	s.watchDoneCh = nil
	s.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
	}
	if doneCh != nil {
		<-doneCh
	}
	if pgid > 0 {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
	if s.job == nil {
		return nil
	}
	return s.job.Close()
}

// ApplySelfRLimitBestEffort applies best-effort POSIX RLIMIT_DATA and optional RLIMIT_CPU caps
// to the current process (usable by plugin worker shims on Linux/macOS; failures are non-fatal).
func ApplySelfRLimitBestEffort(limits SandboxLimits) error {
	if limits.MemoryLimitBytes == 0 {
		limits.MemoryLimitBytes = DefaultPluginMemoryCapBytes
	}
	var cur syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &cur); err != nil {
		return err
	}
	next := cur
	if next.Max == 0 || limits.MemoryLimitBytes < next.Max {
		next.Max = limits.MemoryLimitBytes
	}
	if next.Cur == 0 || limits.MemoryLimitBytes < next.Cur {
		next.Cur = limits.MemoryLimitBytes
	}
	if next.Cur > next.Max {
		next.Cur = next.Max
	}
	err := syscall.Setrlimit(syscall.RLIMIT_DATA, &next)
	if limits.CPUTimeLimitSec > 0 {
		var cpuCur syscall.Rlimit
		if gErr := syscall.Getrlimit(syscall.RLIMIT_CPU, &cpuCur); gErr == nil {
			cpuNext := cpuCur
			if cpuNext.Max == 0 || limits.CPUTimeLimitSec < cpuNext.Max {
				cpuNext.Max = limits.CPUTimeLimitSec
			}
			if cpuNext.Cur == 0 || limits.CPUTimeLimitSec < cpuNext.Cur {
				cpuNext.Cur = limits.CPUTimeLimitSec
			}
			if cpuNext.Cur > cpuNext.Max {
				cpuNext.Cur = cpuNext.Max
			}
			_ = syscall.Setrlimit(syscall.RLIMIT_CPU, &cpuNext)
		}
	}
	return err
}

// ApplySelfNoNewPrivs sets PR_SET_NO_NEW_PRIVS on Linux plugin worker processes (no-op on other POSIX).
func ApplySelfNoNewPrivs() error {
	return applySelfNoNewPrivs()
}

// ApplySelfRLimitFromEnv invokes ApplySelfNoNewPrivs and ApplySelfRLimitBestEffort when executing
// inside a plugin worker process (DEV0_PLUGIN=1), reading caps injected by Supervisor.Start.
// It is a safe no-op for hosts.
func ApplySelfRLimitFromEnv() error {
	if strings.TrimSpace(os.Getenv("DEV0_PLUGIN")) != "1" {
		return nil
	}
	_ = ApplySelfNoNewPrivs()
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
	if raw := strings.TrimSpace(os.Getenv("DEV0_PLUGIN_CPU_TIME_LIMIT_SEC")); raw != "" {
		if parsed, err := strconv.ParseUint(raw, 10, 64); err == nil && parsed > 0 {
			limits.CPUTimeLimitSec = parsed
		}
	}
	return ApplySelfRLimitBestEffort(limits)
}
