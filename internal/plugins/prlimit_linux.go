//go:build linux

package plugins

import "golang.org/x/sys/unix"

// applyChildPrlimit enforces virtual memory (RLIMIT_AS) and process caps (RLIMIT_NPROC)
// on a spawned plugin child process using SYS_PRLIMIT64 via pure-Go golang.org/x/sys/unix.
// Errors are non-fatal when running in restricted containers that forbid lowering rlimits.
func applyChildPrlimit(pid int, limits SandboxLimits) {
	if pid <= 0 {
		return
	}
	if limits.MemoryLimitBytes > 0 {
		var cur unix.Rlimit
		if err := unix.Prlimit(pid, unix.RLIMIT_AS, nil, &cur); err == nil {
			next := cur
			if next.Cur == 0 || limits.MemoryLimitBytes < next.Cur {
				next.Cur = limits.MemoryLimitBytes
			}
			if next.Max != 0 && next.Cur > next.Max {
				next.Cur = next.Max
			}
			_ = unix.Prlimit(pid, unix.RLIMIT_AS, &next, nil)
		}
	}
	if limits.MaxProcesses > 0 {
		var cur unix.Rlimit
		if err := unix.Prlimit(pid, unix.RLIMIT_NPROC, nil, &cur); err == nil {
			next := cur
			capVal := uint64(limits.MaxProcesses)
			if next.Cur == 0 || capVal < next.Cur {
				next.Cur = capVal
			}
			if next.Max != 0 && next.Cur > next.Max {
				next.Cur = next.Max
			}
			_ = unix.Prlimit(pid, unix.RLIMIT_NPROC, &next, nil)
		}
	}
}
