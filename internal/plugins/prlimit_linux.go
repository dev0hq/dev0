//go:build linux

package plugins

import "golang.org/x/sys/unix"

// applyChildPrlimit enforces safe per-process resource caps (RLIMIT_DATA, RLIMIT_NOFILE,
// and RLIMIT_CORE=0) on a spawned plugin child process using SYS_PRLIMIT64 via pure-Go
// golang.org/x/sys/unix. Avoids RLIMIT_AS (which breaks 64-bit Go runtime arenas and
// -race shadow memory) and RLIMIT_NPROC (which counts threads across the entire OS user).
// Errors are non-fatal when running in restricted containers that forbid lowering rlimits.
func applyChildPrlimit(pid int, limits SandboxLimits) {
	if pid <= 0 {
		return
	}
	if limits.MemoryLimitBytes > 0 {
		var cur unix.Rlimit
		if err := unix.Prlimit(pid, unix.RLIMIT_DATA, nil, &cur); err == nil {
			next := cur
			if next.Cur == 0 || limits.MemoryLimitBytes < next.Cur {
				next.Cur = limits.MemoryLimitBytes
			}
			if next.Max != 0 && next.Cur > next.Max {
				next.Cur = next.Max
			}
			_ = unix.Prlimit(pid, unix.RLIMIT_DATA, &next, nil)
		}
	}
	var nofile unix.Rlimit
	if err := unix.Prlimit(pid, unix.RLIMIT_NOFILE, nil, &nofile); err == nil {
		const maxPluginNoFile uint64 = 1024
		next := nofile
		if next.Cur == 0 || maxPluginNoFile < next.Cur {
			next.Cur = maxPluginNoFile
		}
		if next.Max != 0 && next.Cur > next.Max {
			next.Cur = next.Max
		}
		_ = unix.Prlimit(pid, unix.RLIMIT_NOFILE, &next, nil)
	}
	if limits.CPUTimeLimitSec > 0 {
		var cpu unix.Rlimit
		if err := unix.Prlimit(pid, unix.RLIMIT_CPU, nil, &cpu); err == nil {
			next := cpu
			if next.Cur == 0 || limits.CPUTimeLimitSec < next.Cur {
				next.Cur = limits.CPUTimeLimitSec
			}
			if next.Max != 0 && next.Cur > next.Max {
				next.Cur = next.Max
			}
			_ = unix.Prlimit(pid, unix.RLIMIT_CPU, &next, nil)
		}
	}
	zero := unix.Rlimit{Cur: 0, Max: 0}
	_ = unix.Prlimit(pid, unix.RLIMIT_CORE, &zero, nil)
}

// applySelfNoNewPrivs prevents the current Linux plugin process and its descendants from
// gaining new privileges via execve (setuid/file capabilities) using PR_SET_NO_NEW_PRIVS.
func applySelfNoNewPrivs() error {
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}
