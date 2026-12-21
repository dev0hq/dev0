package remote

import (
	"fmt"
	"strings"
)

const (
	DefaultLogLines = 200
	MaxLogLines     = 2000
	MaxLogBytes     = 256 * 1024
	MaxLogLineBytes = 8192
	minTailBytes    = 1024
)

// RedactFunc scrubs secrets from a single log line.
type RedactFunc func(string) string

// NormalizeLogLines validates and bounds requested log line count.
func NormalizeLogLines(lines int) (int, error) {
	if lines < 0 {
		return 0, fmt.Errorf("log lines cannot be negative: %d", lines)
	}
	if lines == 0 {
		return DefaultLogLines, nil
	}
	if lines > MaxLogLines {
		return MaxLogLines, nil
	}
	return lines, nil
}

// BuildLogsCommand builds a safe command to tail bounded logs for a remote service unit.
func BuildLogsCommand(supervisor, unit string, lines int) (string, error) {
	sup, err := ValidateSupervisor(supervisor)
	if err != nil {
		return "", err
	}
	name, err := ValidateServiceName(unit)
	if err != nil {
		return "", err
	}
	n, err := NormalizeLogLines(lines)
	if err != nil {
		return "", err
	}
	quoted := ShellQuote(name)
	switch sup {
	case SupervisorSystemd:
		return fmt.Sprintf("journalctl --user -u %s -n %d --no-pager --output=short-iso", quoted, n), nil
	case SupervisorSupervisord:
		tailBytes := n * 256
		if tailBytes < minTailBytes {
			tailBytes = minTailBytes
		}
		if tailBytes > MaxLogBytes {
			tailBytes = MaxLogBytes
		}
		return fmt.Sprintf("supervisorctl tail -%d %s", tailBytes, quoted), nil
	case SupervisorDockerCompose:
		return fmt.Sprintf("docker compose logs --no-color --tail %d -- %s", n, quoted), nil
	case SupervisorPM2:
		return fmt.Sprintf("pm2 logs %s --nostream --raw --lines %d", quoted, n), nil
	default:
		return "", fmt.Errorf("unsupported supervisor %q", supervisor)
	}
}

// BuildFollowLogsCommand builds a safe streaming follow command (journalctl -f / supervisorctl tail -f)
// for a remote service unit.
func BuildFollowLogsCommand(supervisor, unit string, lines int) (string, error) {
	sup, err := ValidateSupervisor(supervisor)
	if err != nil {
		return "", err
	}
	name, err := ValidateServiceName(unit)
	if err != nil {
		return "", err
	}
	if lines == 0 {
		lines = 100
	}
	n, err := NormalizeLogLines(lines)
	if err != nil {
		return "", err
	}
	quoted := ShellQuote(name)
	switch sup {
	case SupervisorSystemd:
		return fmt.Sprintf("journalctl --user -u %s -f -n %d --no-pager --output=short-iso", quoted, n), nil
	case SupervisorSupervisord:
		return fmt.Sprintf("supervisorctl tail -f %s", quoted), nil
	case SupervisorDockerCompose:
		return fmt.Sprintf("docker compose logs --no-color -f --tail %d -- %s", n, quoted), nil
	case SupervisorPM2:
		return fmt.Sprintf("pm2 logs %s --raw --lines %d", quoted, n), nil
	default:
		return "", fmt.Errorf("unsupported supervisor %q", supervisor)
	}
}

// SanitizeLogLine bounds a single streamed log line to MaxLogLineBytes, strips unsafe control
// characters, and applies redact when non-nil.
func SanitizeLogLine(line string, redact RedactFunc) (string, bool) {
	truncated := false
	line = strings.TrimRight(line, "\r\n")
	if len(line) > MaxLogLineBytes {
		line = line[:MaxLogLineBytes]
		truncated = true
	}
	line = stripUnsafeControlChars(line)
	if redact != nil {
		line = redact(line)
	}
	return line, truncated
}

// ParseLogLines splits raw log output into bounded, sanitized lines, retaining the trailing
// maxLines entries and running redact on each line when non-nil.
func ParseLogLines(raw string, maxLines int, redact RedactFunc) ([]string, bool) {
	truncated := false
	if len(raw) > MaxLogBytes {
		raw = raw[len(raw)-MaxLogBytes:]
		truncated = true
	}
	if maxLines <= 0 || maxLines > MaxLogLines {
		maxLines = DefaultLogLines
	}

	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	parts := strings.Split(normalized, "\n")
	// Drop a single trailing empty element produced by a final newline.
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}

	if len(parts) > maxLines {
		parts = parts[len(parts)-maxLines:]
		truncated = true
	}

	out := make([]string, 0, len(parts))
	for _, line := range parts {
		if len(line) > MaxLogLineBytes {
			line = line[:MaxLogLineBytes]
			truncated = true
		}
		line = stripUnsafeControlChars(line)
		if redact != nil {
			line = redact(line)
		}
		out = append(out, line)
	}
	return out, truncated
}

func stripUnsafeControlChars(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	changed := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 0x20 && c != '\t') || c == 0x7f {
			changed = true
			continue
		}
		b.WriteByte(c)
	}
	if !changed {
		return s
	}
	return b.String()
}
