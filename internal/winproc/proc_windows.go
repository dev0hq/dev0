//go:build windows

package winproc

import (
	"fmt"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ConfigureHiddenWindow prevents cmd from spawning a visible console window on Windows.
func ConfigureHiddenWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &windows.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}

// ConfigureHiddenProcessGroup hides the console window and starts cmd in a new process group.
func ConfigureHiddenProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &windows.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}

// JobLimits optionally bounds memory and CPU usage for processes assigned to a JobObject.
type JobLimits struct {
	MemoryLimitMB int
	CPULimitPct   int
}

// JobObject binds spawned child processes so Windows terminates them automatically
// when the job handle is closed (or the parent exits/crashes).
type JobObject struct {
	mu     sync.Mutex
	handle windows.Handle
}

// NewJobObject creates a Windows Job Object configured with KILL_ON_JOB_CLOSE.
func NewJobObject() (*JobObject, error) {
	return NewJobObjectWithLimits(JobLimits{})
}

// NewJobObjectWithLimits creates a Windows Job Object with KILL_ON_JOB_CLOSE and optional
// memory and CPU rate caps.
func NewJobObjectWithLimits(limits JobLimits) (*JobObject, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("CreateJobObject: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if limits.MemoryLimitMB > 0 {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_JOB_MEMORY
		info.JobMemoryLimit = uintptr(limits.MemoryLimitMB) << 20
	}
	_, err = windows.SetInformationJobObject(
		h,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}
	if limits.CPULimitPct > 0 && limits.CPULimitPct <= 100 {
		type jobCPURateControlInfo struct {
			ControlFlags uint32
			CPURate      uint32
		}
		const (
			jobObjectCPURateControlInformation = 15
			cpuRateControlEnable               = 0x1
			cpuRateControlHardCap              = 0x4
		)
		cpuInfo := jobCPURateControlInfo{
			ControlFlags: cpuRateControlEnable | cpuRateControlHardCap,
			CPURate:      uint32(limits.CPULimitPct * 100),
		}
		_, _ = windows.SetInformationJobObject(
			h,
			jobObjectCPURateControlInformation,
			uintptr(unsafe.Pointer(&cpuInfo)),
			uint32(unsafe.Sizeof(cpuInfo)),
		)
	}
	return &JobObject{handle: h}, nil
}

// Assign attaches an already-started exec.Cmd process to the job object.
func (j *JobObject) Assign(cmd *exec.Cmd) error {
	if j == nil || cmd == nil || cmd.Process == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.handle == 0 {
		return nil
	}
	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		return fmt.Errorf("OpenProcess(%d): %w", cmd.Process.Pid, err)
	}
	defer func() { _ = windows.CloseHandle(procHandle) }()
	if err := windows.AssignProcessToJobObject(j.handle, procHandle); err != nil {
		return fmt.Errorf("AssignProcessToJobObject(%d): %w", cmd.Process.Pid, err)
	}
	return nil
}

// SendGracefulStop returns false on Windows because GUI processes have no shared console
// for GenerateConsoleCtrlEvent; callers should run manifest StopArgs or fall back to JobObject.Close.
func SendGracefulStop(_ *exec.Cmd) bool { return false }

// SendSignal returns false on Windows for POSIX signal names; callers fall back to StopArgs or JobObject.Close.
func SendSignal(_ *exec.Cmd, _ string) bool { return false }

// Close releases the job handle, terminating any assigned child processes.
func (j *JobObject) Close() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	h := j.handle
	j.handle = 0
	j.mu.Unlock()
	if h == 0 {
		return nil
	}
	return windows.CloseHandle(h)
}
