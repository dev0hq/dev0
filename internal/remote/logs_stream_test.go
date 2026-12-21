package remote

import (
	"strings"
	"testing"
)

func TestBuildFollowLogsCommand(t *testing.T) {
	cmd, err := BuildFollowLogsCommand(SupervisorSystemd, "nginx.service", 0)
	if err != nil {
		t.Fatalf("systemd follow command failed: %v", err)
	}
	if cmd != "journalctl --user -u 'nginx.service' -f -n 100 --no-pager --output=short-iso" {
		t.Fatalf("unexpected systemd follow command: %q", cmd)
	}

	cmd, err = BuildFollowLogsCommand(SupervisorSupervisord, "worker:0", 250)
	if err != nil {
		t.Fatalf("supervisord follow command failed: %v", err)
	}
	if cmd != "supervisorctl tail -f 'worker:0'" {
		t.Fatalf("unexpected supervisord follow command: %q", cmd)
	}

	if _, err := BuildFollowLogsCommand(SupervisorSystemd, "nginx;rm -rf /", 50); err == nil {
		t.Fatal("expected shell metacharacters in unit name to be rejected")
	}
	if _, err := BuildFollowLogsCommand("unknown", "nginx.service", 50); err == nil {
		t.Fatal("expected unsupported supervisor to be rejected")
	}
	if _, err := BuildFollowLogsCommand(SupervisorSystemd, "nginx.service", -1); err == nil {
		t.Fatal("expected negative line count to be rejected")
	}
}

func TestSanitizeLogLine(t *testing.T) {
	long := strings.Repeat("a", MaxLogLineBytes+64)
	clean, trunc := SanitizeLogLine(long+"\r\n", nil)
	if !trunc || len(clean) != MaxLogLineBytes {
		t.Fatalf("expected truncated line of length %d, got len=%d trunc=%v", MaxLogLineBytes, len(clean), trunc)
	}

	out, trunc := SanitizeLogLine("ok\x00\x1b[31m secret=abc\r\n", func(s string) string {
		return strings.ReplaceAll(s, "secret=abc", "secret=[REDACTED]")
	})
	if trunc {
		t.Fatalf("did not expect short line truncation")
	}
	if strings.ContainsRune(out, '\x00') || strings.ContainsRune(out, '\x1b') {
		t.Fatalf("expected control characters stripped, got %q", out)
	}
	if !strings.Contains(out, "secret=[REDACTED]") {
		t.Fatalf("expected redactor to run, got %q", out)
	}
}
