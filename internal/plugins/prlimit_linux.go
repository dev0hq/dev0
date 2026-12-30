//go:build linux

package plugins

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// clampUnixRlimit lowers both soft (Cur) and hard (Max) limits to capVal without ever
// attempting to raise above existing cur.Max (avoiding EPERM for unprivileged processes).
func clampUnixRlimit(cur unix.Rlimit, capVal uint64) unix.Rlimit {
	next := cur
	if capVal < next.Max {
		next.Max = capVal
	}
	if capVal < next.Cur {
		next.Cur = capVal
	}
	if next.Cur > next.Max {
		next.Cur = next.Max
	}
	return next
}

// applyChildPrlimit enforces irreversible per-process resource caps (RLIMIT_DATA, RLIMIT_NOFILE,
// RLIMIT_CPU, and RLIMIT_CORE=0) on a spawned plugin child process using SYS_PRLIMIT64 via pure-Go
// golang.org/x/sys/unix. Avoids RLIMIT_AS (which breaks 64-bit Go runtime arenas and -race shadow
// memory) and RLIMIT_NPROC (which counts threads across the entire OS user).
func applyChildPrlimit(pid int, limits SandboxLimits) error {
	if pid <= 0 {
		return nil
	}
	var errs []error
	apply := func(name string, resource int, capVal uint64) {
		var cur unix.Rlimit
		if err := unix.Prlimit(pid, resource, nil, &cur); err != nil {
			if !errors.Is(err, unix.ESRCH) {
				errs = append(errs, fmt.Errorf("get %s: %w", name, err))
			}
			return
		}
		next := clampUnixRlimit(cur, capVal)
		if err := unix.Prlimit(pid, resource, &next, nil); err != nil && !errors.Is(err, unix.ESRCH) {
			errs = append(errs, fmt.Errorf("set %s: %w", name, err))
		}
	}
	if limits.MemoryLimitBytes > 0 {
		apply("RLIMIT_DATA", unix.RLIMIT_DATA, limits.MemoryLimitBytes)
	}
	apply("RLIMIT_NOFILE", unix.RLIMIT_NOFILE, defaultPluginMaxNoFile)
	if limits.CPUTimeLimitSec > 0 {
		apply("RLIMIT_CPU", unix.RLIMIT_CPU, limits.CPUTimeLimitSec)
	}
	zero := unix.Rlimit{Cur: 0, Max: 0}
	if err := unix.Prlimit(pid, unix.RLIMIT_CORE, &zero, nil); err != nil && !errors.Is(err, unix.ESRCH) {
		errs = append(errs, fmt.Errorf("set RLIMIT_CORE: %w", err))
	}
	return errors.Join(errs...)
}

// applyLinuxNoNewPrivsWrapper wraps cmd with `setpriv --no-new-privs --` when util-linux's
// setpriv binary is available so uncooperative non-Go plugin binaries cannot acquire new
// privileges via execve (setuid/file capabilities). Idempotent and safe if setpriv is absent.
func applyLinuxNoNewPrivsWrapper(cmd *exec.Cmd) {
	if cmd == nil || cmd.Path == "" || len(cmd.Args) == 0 {
		return
	}
	if filepath.Base(cmd.Path) == "setpriv" && len(cmd.Args) >= 3 && cmd.Args[1] == "--no-new-privs" {
		return
	}
	setprivPath, err := exec.LookPath("setpriv")
	if err != nil {
		return
	}
	origArgs := append([]string(nil), cmd.Args...)
	origArgs[0] = cmd.Path
	cmd.Path = setprivPath
	cmd.Args = append([]string{setprivPath, "--no-new-privs", "--"}, origArgs...)
}

// applySelfNoNewPrivs prevents the current Linux plugin process and its descendants from
// gaining new privileges via execve (setuid/file capabilities) using PR_SET_NO_NEW_PRIVS.
func applySelfNoNewPrivs() error {
	return unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)
}
