//go:build linux

package plugins

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestClampUnixRlimit(t *testing.T) {
	inf := unix.Rlimit{Cur: unix.RLIM_INFINITY, Max: unix.RLIM_INFINITY}
	got := clampUnixRlimit(inf, 128<<20)
	if got.Cur != 128<<20 || got.Max != 128<<20 {
		t.Fatalf("infinity clamp got=%+v, want %d/%d", got, 128<<20, 128<<20)
	}

	tight := unix.Rlimit{Cur: 64, Max: 100}
	got = clampUnixRlimit(tight, 500)
	if got.Cur != 64 || got.Max != 100 {
		t.Fatalf("must not raise tighter limit: got=%+v, want 64/100", got)
	}

	mixed := unix.Rlimit{Cur: 200, Max: 200}
	got = clampUnixRlimit(mixed, 45)
	if got.Cur != 45 || got.Max != 45 {
		t.Fatalf("lower both cur and max: got=%+v, want 45/45", got)
	}

	core := clampUnixRlimit(inf, 0)
	if core.Cur != 0 || core.Max != 0 {
		t.Fatalf("core zero clamp got=%+v, want 0/0", core)
	}
}

func readProcNoNewPrivs(pid int) (string, error) {
	path := fmt.Sprintf("/proc/%d/status", pid)
	if pid == 0 {
		path = "/proc/self/status"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "NoNewPrivs:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "NoNewPrivs:")), nil
		}
	}
	return "", fmt.Errorf("NoNewPrivs not found in %s", path)
}

func TestLinuxSandboxAssignEnforcesPrlimitAndNoNewPrivs(t *testing.T) {
	limits := SandboxLimits{
		MemoryLimitBytes: 128 << 20,
		MaxProcesses:     4,
		CPUTimeLimitSec:  45,
	}
	sb, err := NewSandbox(limits)
	if err != nil {
		t.Fatalf("NewSandbox: %v", err)
	}

	// Verify idempotency of host-enforced setpriv wrapper.
	wrapCheck := exec.Command("/bin/sh", "-c", "true")
	applyLinuxNoNewPrivsWrapper(wrapCheck)
	firstArgs := append([]string(nil), wrapCheck.Args...)
	applyLinuxNoNewPrivsWrapper(wrapCheck)
	if strings.Join(wrapCheck.Args, "\x00") != strings.Join(firstArgs, "\x00") {
		t.Fatalf("expected idempotent setpriv wrapper, got %#v vs %#v", wrapCheck.Args, firstArgs)
	}

	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	sb.ConfigureCmd(cmd)
	if err := cmd.Start(); err != nil {
		_ = sb.Close()
		t.Fatalf("Start: %v", err)
	}
	pid := cmd.Process.Pid
	defer func() {
		_ = sb.Close()
		_, _ = cmd.Process.Wait()
	}()

	if err := applyChildPrlimit(pid, limits); err != nil {
		t.Fatalf("applyChildPrlimit(%d): %v", pid, err)
	}
	if err := sb.Assign(cmd); err != nil {
		t.Fatalf("Assign: %v", err)
	}

	checkLimit := func(name string, res int, wantMax uint64) {
		t.Helper()
		var got unix.Rlimit
		if err := unix.Prlimit(pid, res, nil, &got); err != nil {
			t.Fatalf("Prlimit get %s: %v", name, err)
		}
		if got.Cur > wantMax || got.Max > wantMax {
			t.Fatalf("%s not clamped: got cur=%d max=%d want <= %d", name, got.Cur, got.Max, wantMax)
		}
	}
	checkLimit("RLIMIT_DATA", unix.RLIMIT_DATA, 128<<20)
	checkLimit("RLIMIT_NOFILE", unix.RLIMIT_NOFILE, defaultPluginMaxNoFile)
	checkLimit("RLIMIT_CPU", unix.RLIMIT_CPU, 45)
	checkLimit("RLIMIT_CORE", unix.RLIMIT_CORE, 0)

	rawLimits, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", pid))
	if err != nil {
		t.Fatalf("read /proc/%d/limits: %v", pid, err)
	}
	limText := string(rawLimits)
	if !strings.Contains(limText, "Max core file size") || !strings.Contains(limText, "Max cpu time") {
		t.Fatalf("unexpected /proc/%d/limits content:\n%s", pid, limText)
	}

	if _, err := exec.LookPath("setpriv"); err == nil {
		// Wait briefly for execve through setpriv to commit NoNewPrivs.
		deadline := time.Now().Add(2 * time.Second)
		var nnp string
		for time.Now().Before(deadline) {
			nnp, err = readProcNoNewPrivs(pid)
			if err == nil && nnp == "1" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err != nil || nnp != "1" {
			t.Fatalf("expected host-enforced NoNewPrivs=1 on child pid %d, got %q (err=%v)", pid, nnp, err)
		}
	}
}

func TestLinuxSandboxHelperProcess(t *testing.T) {
	mode := os.Getenv("DEV0_SANDBOX_HELPER")
	switch mode {
	case "":
		return
	case "self":
		if err := ApplySelfRLimitFromEnv(); err != nil {
			fmt.Fprintf(os.Stderr, "ApplySelfRLimitFromEnv: %v\n", err)
			os.Exit(2)
		}
		nnp, err := readProcNoNewPrivs(0)
		if err != nil {
			fmt.Fprintf(os.Stderr, "readProcNoNewPrivs: %v\n", err)
			os.Exit(3)
		}
		var dataLim, cpuLim unix.Rlimit
		if err := unix.Getrlimit(unix.RLIMIT_DATA, &dataLim); err != nil {
			fmt.Fprintf(os.Stderr, "getrlimit data: %v\n", err)
			os.Exit(4)
		}
		if err := unix.Getrlimit(unix.RLIMIT_CPU, &cpuLim); err != nil {
			fmt.Fprintf(os.Stderr, "getrlimit cpu: %v\n", err)
			os.Exit(5)
		}
		nnpVal, _ := strconv.Atoi(nnp)
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{
			"noNewPrivs": nnpVal,
			"dataCur":    dataLim.Cur,
			"dataMax":    dataLim.Max,
			"cpuCur":     cpuLim.Cur,
			"cpuMax":     cpuLim.Max,
		})
		os.Exit(0)
	default:
		os.Exit(99)
	}
}

func TestLinuxCooperativeApplySelfRLimitFromEnv(t *testing.T) {
	const wantMemLimit uint64 = 512 << 20
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestLinuxSandboxHelperProcess$")
	cmd.Env = append(os.Environ(),
		"GOMAXPROCS=1",
		"DEV0_PLUGIN=1",
		"DEV0_SANDBOX_HELPER=self",
		fmt.Sprintf("DEV0_PLUGIN_MEMORY_LIMIT_BYTES=%d", wantMemLimit),
		"DEV0_PLUGIN_CPU_TIME_LIMIT_SEC=30",
	)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper failed: %v (out=%s stderr=%s)", err, string(out), stderr.String())
	}
	var got struct {
		NoNewPrivs int    `json:"noNewPrivs"`
		DataCur    uint64 `json:"dataCur"`
		DataMax    uint64 `json:"dataMax"`
		CPUCur     uint64 `json:"cpuCur"`
		CPUMax     uint64 `json:"cpuMax"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("decode helper output %q: %v", string(out), err)
	}
	if got.NoNewPrivs != 1 || got.DataCur == 0 || got.DataCur > wantMemLimit || got.DataMax == 0 || got.DataMax > wantMemLimit || got.CPUCur > 30 || got.CPUMax > 30 {
		t.Fatalf("unexpected self-rlimit result: %+v", got)
	}
}

func TestLinuxSandboxEnforcesHardCPULimit(t *testing.T) {
	sb, err := NewSandbox(SandboxLimits{
		MemoryLimitBytes: 256 << 20,
		MaxProcesses:     4,
		CPUTimeLimitSec:  1,
	})
	if err != nil {
		t.Fatalf("NewSandbox: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "while :; do :; done")
	sb.ConfigureCmd(cmd)
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		_ = sb.Close()
		t.Fatalf("Start: %v", err)
	}
	if err := sb.Assign(cmd); err != nil {
		_ = sb.Close()
		_, _ = cmd.Process.Wait()
		t.Fatalf("Assign: %v", err)
	}
	waitErr := cmd.Wait()
	_ = sb.Close()
	if ctx.Err() != nil {
		t.Fatalf("child was not terminated by RLIMIT_CPU=1 before 10s deadline (stderr=%s)", stderrBuf.String())
	}
	if waitErr == nil {
		t.Fatalf("expected non-zero exit from RLIMIT_CPU=1 termination, got nil")
	}
	ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() || (ws.Signal() != syscall.SIGXCPU && ws.Signal() != syscall.SIGKILL) {
		t.Fatalf("expected SIGXCPU or SIGKILL termination from RLIMIT_CPU=1, got err=%v waitStatus=%v stderr=%s", waitErr, ws, stderrBuf.String())
	}
}
