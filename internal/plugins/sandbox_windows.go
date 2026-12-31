//go:build windows

package plugins

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"github.com/dev0hq/dev0/internal/winproc"
	"golang.org/x/sys/windows"
)

const (
	// DefaultPluginMemoryCapBytes limits a Tier B plugin process tree to 256 MiB committed memory.
	DefaultPluginMemoryCapBytes uint64 = 256 << 20
	// DefaultPluginMaxProcesses limits concurrent child processes inside a plugin sandbox.
	DefaultPluginMaxProcesses uint32 = 8
	// DefaultPluginCPUTimeLimitSec bounds per-process CPU time for supervised Tier B plugins.
	DefaultPluginCPUTimeLimitSec uint64 = 3600
)

// SandboxLimits configures OS-level memory, CPU, and process caps for supervised Tier B plugins.
type SandboxLimits struct {
	MemoryLimitBytes uint64
	MaxProcesses     uint32
	CPULimitPercent  uint32 // 1..100 hard cap on Windows Job Object when non-zero
	CPUTimeLimitSec  uint64 // optional per-process CPU time cap in seconds when non-zero
}

// DefaultSandboxLimits returns safe default resource limits for Tier B plugins.
func DefaultSandboxLimits() SandboxLimits {
	return SandboxLimits{
		MemoryLimitBytes: DefaultPluginMemoryCapBytes,
		MaxProcesses:     DefaultPluginMaxProcesses,
		CPUTimeLimitSec:  DefaultPluginCPUTimeLimitSec,
	}
}

// Sandbox applies Windows Job Object memory, active-process, and kill-on-close caps to a plugin.
// Child processes are launched with CREATE_SUSPENDED so they join the Job Object before running.
type Sandbox struct {
	mu     sync.Mutex
	handle windows.Handle
	limits SandboxLimits
}

// NewSandbox creates a Windows Job Object enforcing KILL_ON_JOB_CLOSE plus memory & process count caps.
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
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create plugin sandbox job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS |
		windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY |
		windows.JOB_OBJECT_LIMIT_JOB_MEMORY
	info.BasicLimitInformation.ActiveProcessLimit = limits.MaxProcesses
	info.ProcessMemoryLimit = uintptr(limits.MemoryLimitBytes)
	info.JobMemoryLimit = uintptr(limits.MemoryLimitBytes)

	if limits.CPUTimeLimitSec > 0 {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PROCESS_TIME
		// Windows measures job time limits in 100-nanosecond ticks.
		info.BasicLimitInformation.PerProcessUserTimeLimit = int64(limits.CPUTimeLimitSec) * 10_000_000
	}

	_, err = windows.SetInformationJobObject(
		h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("configure plugin sandbox job limits: %w", err)
	}
	if limits.CPULimitPercent > 0 && limits.CPULimitPercent <= 100 {
		var cpuInfo struct {
			ControlFlags uint32
			CpuRate      uint32
		}
		const (
			jobObjectCPURateControlEnable  uint32 = 0x1
			jobObjectCPURateControlHardCap uint32 = 0x4
		)
		cpuInfo.ControlFlags = jobObjectCPURateControlEnable | jobObjectCPURateControlHardCap
		cpuInfo.CpuRate = limits.CPULimitPercent * 100
		_, err = windows.SetInformationJobObject(
			h,
			windows.JobObjectCpuRateControlInformation,
			uintptr(unsafe.Pointer(&cpuInfo)),
			uint32(unsafe.Sizeof(cpuInfo)),
		)
		if err != nil {
			_ = windows.CloseHandle(h)
			return nil, fmt.Errorf("configure plugin sandbox CPU rate cap: %w", err)
		}
	}
	return &Sandbox{handle: h, limits: limits}, nil
}

// ConfigureCmd hides the child console window and spawns suspended so Assign attaches the
// Job Object before any plugin instructions execute.
func (s *Sandbox) ConfigureCmd(cmd *exec.Cmd) {
	winproc.ConfigureHiddenWindow(cmd)
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
}

// Assign attaches the suspended plugin process to the resource-capped Windows Job Object
// and resumes its primary thread.
func (s *Sandbox) Assign(cmd *exec.Cmd) error {
	if s == nil || cmd == nil || cmd.Process == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}
	pid := uint32(cmd.Process.Pid)
	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("open plugin process %d: %w", pid, err)
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()
	if err := windows.AssignProcessToJobObject(s.handle, procHandle); err != nil {
		return fmt.Errorf("assign plugin process %d to sandbox job: %w", pid, err)
	}
	if err := resumeProcessThreads(pid); err != nil {
		return fmt.Errorf("resume suspended plugin process %d: %w", pid, err)
	}
	return nil
}

func resumeProcessThreads(pid uint32) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return fmt.Errorf("snapshot threads: %w", err)
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Thread32First(snap, &entry); err != nil {
		return fmt.Errorf("enumerate first thread: %w", err)
	}
	resumed := 0
	for {
		if entry.OwnerProcessID == pid {
			th, oerr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
			if oerr == nil {
				_, rerr := windows.ResumeThread(th)
				_ = windows.CloseHandle(th)
				if rerr == nil {
					resumed++
				}
			}
		}
		if err := windows.Thread32Next(snap, &entry); err != nil {
			break
		}
	}
	if resumed == 0 {
		return fmt.Errorf("no threads resumed for pid %d", pid)
	}
	return nil
}

// Limits returns the active resource caps enforced by this sandbox.
func (s *Sandbox) Limits() SandboxLimits {
	if s == nil {
		return DefaultSandboxLimits()
	}
	return s.limits
}

// Close releases the Windows Job Object handle, terminating all processes inside the sandbox.
func (s *Sandbox) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	h := s.handle
	s.handle = 0
	s.mu.Unlock()
	if h == 0 {
		return nil
	}
	return windows.CloseHandle(h)
}

// ApplySelfRLimitBestEffort is a no-op on Windows where Job Object memory limits are enforced instead.
func ApplySelfRLimitBestEffort(_ SandboxLimits) error { return nil }

// ApplySelfRLimitFromEnv is a no-op on Windows where Job Object memory limits are enforced instead.
func ApplySelfRLimitFromEnv() error { return nil }

// ApplySelfNoNewPrivs is a no-op on Windows (Linux PR_SET_NO_NEW_PRIVS equivalent).
func ApplySelfNoNewPrivs() error { return nil }
