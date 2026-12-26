//go:build windows

package plugins

import (
	"fmt"
	"os/exec"
	"sync"
	"unsafe"

	"github.com/dev0hq/dev0/internal/winproc"
	"golang.org/x/sys/windows"
)

const (
	// DefaultPluginMemoryCapBytes limits a Tier B plugin process tree to 256 MiB committed memory.
	DefaultPluginMemoryCapBytes uint64 = 256 << 20
	// DefaultPluginMaxProcesses limits concurrent child processes inside a plugin sandbox.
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

// Sandbox applies Windows Job Object memory, active-process, and kill-on-close caps to a plugin.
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
	return &Sandbox{handle: h, limits: limits}, nil
}

// ConfigureCmd hides the child console window on Windows before cmd.Start().
func (s *Sandbox) ConfigureCmd(cmd *exec.Cmd) {
	winproc.ConfigureHiddenWindow(cmd)
}

// Assign attaches an already-started plugin process to the resource-capped Windows Job Object.
func (s *Sandbox) Assign(cmd *exec.Cmd) error {
	if s == nil || cmd == nil || cmd.Process == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle == 0 {
		return nil
	}
	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("open plugin process %d: %w", cmd.Process.Pid, err)
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()
	if err := windows.AssignProcessToJobObject(s.handle, procHandle); err != nil {
		return fmt.Errorf("assign plugin process %d to sandbox job: %w", cmd.Process.Pid, err)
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
