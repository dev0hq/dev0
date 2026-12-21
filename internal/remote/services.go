package remote

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	ActionStatus  = "status"
	ActionStart   = "start"
	ActionStop    = "stop"
	ActionRestart = "restart"
)

// serviceNameRe strictly allowlists systemd unit names (e.g. nginx.service, worker@1.service)
// and supervisord process names (e.g. workers:laravel_00) with no shell metacharacters.
var serviceNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:@-]{0,127}$`)

var supervisorPIDRe = regexp.MustCompile(`\bpid\s+(\d+)\b`)

// RemoteService represents a single service status parsed from systemd or supervisord.
type RemoteService struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	RawState    string `json:"rawState,omitempty"`
	SubState    string `json:"subState,omitempty"`
	Description string `json:"description,omitempty"`
	Supervisor  string `json:"supervisor"`
	PID         int    `json:"pid,omitempty"`
}

// ValidateServiceName enforces a strict allowlist regex on systemd/supervisord unit names
// to prevent command and option injection.
func ValidateServiceName(name string) (string, error) {
	if HasControlChars(name) {
		return "", fmt.Errorf("service name contains control characters")
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("service name is required")
	}
	if strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("service name %q cannot contain '..'", name)
	}
	if !serviceNameRe.MatchString(trimmed) {
		return "", fmt.Errorf("invalid service name %q", name)
	}
	return trimmed, nil
}

// ValidateServiceAction validates and normalizes a service control action.
func ValidateServiceAction(action string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(action))
	switch norm {
	case ActionStatus, ActionStart, ActionStop, ActionRestart:
		return norm, nil
	default:
		return "", fmt.Errorf("unsupported service action %q (use status, start, stop, or restart)", action)
	}
}

// ShellQuote wraps s in POSIX single quotes, escaping embedded single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// BuildListServicesCommand returns the safe command to list units for supervisor.
func BuildListServicesCommand(supervisor string) (string, error) {
	sup, err := ValidateSupervisor(supervisor)
	if err != nil {
		return "", err
	}
	switch sup {
	case SupervisorSystemd:
		return "systemctl --user list-units --type=service --all --no-pager --no-legend --plain", nil
	case SupervisorSupervisord:
		return "supervisorctl status", nil
	default:
		return "", fmt.Errorf("unsupported supervisor %q", supervisor)
	}
}

// BuildServiceCommand returns a safe shell-escaped command for controlling a remote service.
func BuildServiceCommand(supervisor, action, unit string) (string, error) {
	sup, err := ValidateSupervisor(supervisor)
	if err != nil {
		return "", err
	}
	act, err := ValidateServiceAction(action)
	if err != nil {
		return "", err
	}
	name, err := ValidateServiceName(unit)
	if err != nil {
		return "", err
	}
	quoted := ShellQuote(name)
	switch sup {
	case SupervisorSystemd:
		if act == ActionStatus {
			return fmt.Sprintf("systemctl --user status --no-pager -- %s", quoted), nil
		}
		return fmt.Sprintf("systemctl --user %s -- %s", act, quoted), nil
	case SupervisorSupervisord:
		return fmt.Sprintf("supervisorctl %s %s", act, quoted), nil
	default:
		return "", fmt.Errorf("unsupported supervisor %q", supervisor)
	}
}

// ParseSystemdUnits parses `systemctl --user list-units --type=service --all --no-pager --no-legend --plain` output.
func ParseSystemdUnits(output string) []RemoteService {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	out := make([]RemoteService, 0)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		line = strings.TrimLeft(line, "●* ")
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		unit := fields[0]
		if _, err := ValidateServiceName(unit); err != nil {
			continue
		}
		load := strings.ToLower(fields[1])
		active := strings.ToLower(fields[2])
		sub := strings.ToLower(fields[3])
		desc := ""
		if len(fields) > 4 {
			desc = strings.Join(fields[4:], " ")
		}
		if load == "not-found" && active == "inactive" {
			// Still keep with stopped state so callers see missing declared units.
			sub = "not-found"
		}
		out = append(out, RemoteService{
			Name:        unit,
			State:       normalizeSystemdState(active, sub),
			RawState:    active,
			SubState:    sub,
			Description: desc,
			Supervisor:  SupervisorSystemd,
		})
	}
	return out
}

func normalizeSystemdState(active, sub string) string {
	switch active {
	case "active":
		if sub == "failed" {
			return "failed"
		}
		return "running"
	case "activating", "reloading":
		return "starting"
	case "deactivating":
		return "stopping"
	case "failed":
		return "failed"
	case "inactive":
		return "stopped"
	default:
		return "unknown"
	}
}

// ParseSupervisorStatus parses `supervisorctl status` output.
func ParseSupervisorStatus(output string) []RemoteService {
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	out := make([]RemoteService, 0)
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		if _, err := ValidateServiceName(name); err != nil {
			continue
		}
		rawState := strings.ToUpper(fields[1])
		desc := ""
		if len(fields) > 2 {
			desc = strings.Join(fields[2:], " ")
		}
		pid := 0
		if m := supervisorPIDRe.FindStringSubmatch(desc); len(m) == 2 {
			if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
				pid = n
			}
		}
		out = append(out, RemoteService{
			Name:        name,
			State:       normalizeSupervisorState(rawState),
			RawState:    strings.ToLower(rawState),
			Description: desc,
			Supervisor:  SupervisorSupervisord,
			PID:         pid,
		})
	}
	return out
}

func normalizeSupervisorState(state string) string {
	switch state {
	case "RUNNING":
		return "running"
	case "STOPPED":
		return "stopped"
	case "STARTING":
		return "starting"
	case "STOPPING":
		return "stopping"
	case "FATAL", "EXITED", "BACKOFF":
		return "failed"
	default:
		return "unknown"
	}
}
