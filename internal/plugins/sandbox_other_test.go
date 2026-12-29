//go:build !windows

package plugins

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBuildDarwinRLimitScriptAndWrapper(t *testing.T) {
	limits := SandboxLimits{
		MemoryLimitBytes: 256 << 20,
		MaxProcesses:     8,
	}
	script := buildDarwinRLimitScript(limits)
	for _, want := range []string{"ulimit -c 0", "ulimit -n 1024", "ulimit -d 262144", `exec "$@"`} {
		if !strings.Contains(script, want) {
			t.Fatalf("expected %q in darwin rlimit script %q", want, script)
		}
	}

	cmd := exec.Command("/usr/bin/true", "--flag")
	applyDarwinRLimitWrapper(cmd, limits)
	if cmd.Path != "/bin/sh" {
		t.Fatalf("expected /bin/sh wrapper, got %q", cmd.Path)
	}
	if len(cmd.Args) < 6 || cmd.Args[1] != "-c" || cmd.Args[3] != "--" || cmd.Args[4] != "/usr/bin/true" || cmd.Args[5] != "--flag" {
		t.Fatalf("unexpected wrapped args: %#v", cmd.Args)
	}

	// Idempotent second call.
	before := append([]string(nil), cmd.Args...)
	applyDarwinRLimitWrapper(cmd, limits)
	if strings.Join(cmd.Args, "\x00") != strings.Join(before, "\x00") {
		t.Fatalf("expected idempotent wrapper, got %#v vs %#v", cmd.Args, before)
	}
}

func TestPosixSandboxWatchdogClose(t *testing.T) {
	sb, err := NewSandbox(DefaultSandboxLimits())
	if err != nil {
		t.Fatalf("NewSandbox: %v", err)
	}
	cmd := exec.Command("/bin/sh", "-c", "sleep 30")
	sb.ConfigureCmd(cmd)
	if err := cmd.Start(); err != nil {
		_ = sb.Close()
		t.Fatalf("Start: %v", err)
	}
	if err := sb.Assign(cmd); err != nil {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = sb.Close()
		t.Fatalf("Assign: %v", err)
	}
	if err := sb.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Second Close is safe and idempotent.
	if err := sb.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	_, _ = cmd.Process.Wait()
}
