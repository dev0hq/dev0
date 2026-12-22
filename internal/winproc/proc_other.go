//go:build !windows

package winproc

import (
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	jobGracefulWaitTimeout = 250 * time.Millisecond
	jobPollInterval        = 20 * time.Millisecond
)

func safeProcessGroupID(pid int) int {
	if pid <= 0 {
		return 0
	}
	pgid, err := syscall.Getpgid(pid)
	if err != nil || pgid <= 0 {
		return 0
	}
	// Never signal our own process group if the child did not get Setpgid.
	if selfPGID := syscall.Getpgrp(); pgid == selfPGID {
		return 0
	}
	return pgid
}

func signalProcessOrGroup(pid, pgid int, sig syscall.Signal) error {
	if pgid > 0 {
		return syscall.Kill(-pgid, sig)
	}
	if pid > 0 {
		return syscall.Kill(pid, sig)
	}
	return nil
}

func isProcessOrGroupAlive(pid, pgid int) bool {
	target := pid
	if pgid > 0 {
		target = -pgid
	}
	if target == 0 {
		return false
	}
	err := syscall.Kill(target, 0)
	// ESRCH means no such process/group; EPERM means it exists but is inaccessible.
	return err == nil || err == syscall.EPERM
}

// SendGracefulStop sends SIGTERM to cmd's process group (when isolated) or process on POSIX platforms.
func SendGracefulStop(cmd *exec.Cmd) bool {
	return SendSignal(cmd, "SIGTERM")
}

// SendSignal sends a named POSIX signal (SIGTERM, SIGINT, SIGHUP, SIGQUIT) to cmd's process group or process.
func SendSignal(cmd *exec.Cmd, sigName string) bool {
	if cmd == nil || cmd.Process == nil {
		return false
	}
	var sig syscall.Signal
	switch strings.ToUpper(strings.TrimSpace(sigName)) {
	case "", "SIGTERM":
		sig = syscall.SIGTERM
	case "SIGINT":
		sig = syscall.SIGINT
	case "SIGHUP":
		sig = syscall.SIGHUP
	case "SIGQUIT":
		sig = syscall.SIGQUIT
	default:
		return false
	}
	pid := cmd.Process.Pid
	if pgid := safeProcessGroupID(pid); pgid > 0 {
		return syscall.Kill(-pgid, sig) == nil
	}
	return cmd.Process.Signal(sig) == nil
}

// ConfigureHiddenWindow is a no-op on POSIX platforms.
func ConfigureHiddenWindow(_ *exec.Cmd) {}

// ConfigureHiddenProcessGroup places cmd in its own process group so signals target the entire tree.
func ConfigureHiddenProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// JobLimits optionally bounds memory and CPU usage for processes assigned to a JobObject.
type JobLimits struct {
	MemoryLimitMB int
	CPULimitPct   int
}

// JobObject tracks spawned POSIX processes/process groups and terminates them cleanly on Close.
type JobObject struct {
	mu     sync.Mutex
	procs  map[int]int // pid -> isolated pgid (0 if sharing parent's pgid)
	limits JobLimits
	closed bool
}

// NewJobObject creates a POSIX process-group tracker mimicking Windows JobObject semantics.
func NewJobObject() (*JobObject, error) {
	return NewJobObjectWithLimits(JobLimits{})
}

// NewJobObjectWithLimits creates a POSIX process-group tracker recording optional resource hints.
func NewJobObjectWithLimits(limits JobLimits) (*JobObject, error) {
	return &JobObject{procs: make(map[int]int), limits: limits}, nil
}

// Assign records an already-started exec.Cmd PID (and isolated PGID, if any) in the JobObject.
func (j *JobObject) Assign(cmd *exec.Cmd) error {
	if j == nil || cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return nil
	}
	pgid := safeProcessGroupID(pid)

	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return nil
	}
	if j.procs == nil {
		j.procs = make(map[int]int)
	}
	j.procs[pid] = pgid
	return nil
}

func (j *JobObject) snapshotProcs() map[int]int {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.procs) == 0 {
		return nil
	}
	out := make(map[int]int, len(j.procs))
	for pid, pgid := range j.procs {
		out[pid] = pgid
	}
	return out
}

// Close sends SIGTERM to each tracked process group, waits briefly (<= 250ms), then sends SIGKILL to survivors.
func (j *JobObject) Close() error {
	if j == nil {
		return nil
	}
	j.mu.Lock()
	if j.closed {
		j.mu.Unlock()
		return nil
	}
	j.closed = true
	targets := j.procs
	j.procs = nil
	j.mu.Unlock()

	if len(targets) == 0 {
		return nil
	}

	for pid, pgid := range targets {
		_ = signalProcessOrGroup(pid, pgid, syscall.SIGTERM)
	}

	deadline := time.Now().Add(jobGracefulWaitTimeout)
	for time.Now().Before(deadline) {
		anyAlive := false
		for pid, pgid := range targets {
			if isProcessOrGroupAlive(pid, pgid) {
				anyAlive = true
				break
			}
		}
		if !anyAlive {
			return nil
		}
		time.Sleep(jobPollInterval)
	}

	for pid, pgid := range targets {
		if isProcessOrGroupAlive(pid, pgid) {
			_ = signalProcessOrGroup(pid, pgid, syscall.SIGKILL)
		}
	}
	return nil
}
