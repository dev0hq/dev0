package remote

import (
	"encoding/json"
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
	case SupervisorDockerCompose:
		return "docker compose ps --all --format json", nil
	case SupervisorPM2:
		return "pm2 jlist", nil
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
	case SupervisorDockerCompose:
		switch act {
		case ActionStatus:
			return fmt.Sprintf("docker compose ps --all --format json -- %s", quoted), nil
		case ActionStart:
			return fmt.Sprintf("docker compose up -d -- %s", quoted), nil
		case ActionStop:
			return fmt.Sprintf("docker compose stop -- %s", quoted), nil
		case ActionRestart:
			return fmt.Sprintf("docker compose restart -- %s", quoted), nil
		}
	case SupervisorPM2:
		switch act {
		case ActionStatus:
			return fmt.Sprintf("pm2 describe %s", quoted), nil
		case ActionStart, ActionStop, ActionRestart:
			return fmt.Sprintf("pm2 %s %s", act, quoted), nil
		}
	default:
		return "", fmt.Errorf("unsupported supervisor %q", supervisor)
	}
	return "", fmt.Errorf("unsupported service action %q for supervisor %q", action, supervisor)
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

type dockerComposePSEntry struct {
	Service string `json:"Service"`
	Name    string `json:"Name"`
	State   string `json:"State"`
	Status  string `json:"Status"`
	Health  string `json:"Health"`
	Image   string `json:"Image"`
}

// ParseDockerComposeServices parses `docker compose ps --all --format json` output
// (supporting both a JSON array and newline-delimited JSON objects).
func ParseDockerComposeServices(output string) []RemoteService {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return []RemoteService{}
	}
	var entries []dockerComposePSEntry
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
			return []RemoteService{}
		}
	} else {
		for _, rawLine := range strings.Split(strings.ReplaceAll(trimmed, "\r\n", "\n"), "\n") {
			line := strings.TrimSpace(rawLine)
			if line == "" || !strings.HasPrefix(line, "{") {
				continue
			}
			var e dockerComposePSEntry
			if err := json.Unmarshal([]byte(line), &e); err == nil {
				entries = append(entries, e)
			}
		}
	}
	out := make([]RemoteService, 0, len(entries))
	for _, e := range entries {
		name := strings.TrimSpace(e.Service)
		if name == "" {
			name = strings.TrimSpace(e.Name)
		}
		validName, err := ValidateServiceName(name)
		if err != nil {
			continue
		}
		rawState := strings.ToLower(strings.TrimSpace(e.State))
		desc := strings.TrimSpace(e.Status)
		if desc == "" {
			desc = strings.TrimSpace(e.Image)
		}
		out = append(out, RemoteService{
			Name:        validName,
			State:       normalizeDockerComposeState(rawState, e.Status),
			RawState:    rawState,
			SubState:    strings.ToLower(strings.TrimSpace(e.Health)),
			Description: desc,
			Supervisor:  SupervisorDockerCompose,
		})
	}
	return out
}

func normalizeDockerComposeState(state, status string) string {
	switch state {
	case "running":
		return "running"
	case "restarting", "created":
		return "starting"
	case "removing":
		return "stopping"
	case "dead":
		return "failed"
	case "exited":
		lower := strings.ToLower(status)
		if strings.Contains(lower, "exited (0)") {
			return "stopped"
		}
		if strings.Contains(lower, "exited (") {
			return "failed"
		}
		return "stopped"
	case "paused", "stopped":
		return "stopped"
	default:
		return "unknown"
	}
}

type pm2ListEntry struct {
	Name   string `json:"name"`
	PID    int    `json:"pid"`
	PM2Env struct {
		Status string `json:"status"`
		Exec   string `json:"exec_mode"`
	} `json:"pm2_env"`
}

// ParsePM2Services parses `pm2 jlist` JSON array output into normalized RemoteService entries.
func ParsePM2Services(output string) []RemoteService {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return []RemoteService{}
	}
	var entries []pm2ListEntry
	parsed := false
	// PM2 may prefix `[PM2] ...` banner lines before the JSON array; try each '[' boundary.
	for off := 0; off < len(trimmed); {
		rel := strings.IndexByte(trimmed[off:], '[')
		if rel < 0 {
			break
		}
		pos := off + rel
		if err := json.Unmarshal([]byte(trimmed[pos:]), &entries); err == nil {
			parsed = true
			break
		}
		off = pos + 1
	}
	if !parsed {
		return []RemoteService{}
	}
	out := make([]RemoteService, 0, len(entries))
	for _, e := range entries {
		validName, err := ValidateServiceName(e.Name)
		if err != nil {
			continue
		}
		rawState := strings.ToLower(strings.TrimSpace(e.PM2Env.Status))
		pid := e.PID
		if pid < 0 {
			pid = 0
		}
		out = append(out, RemoteService{
			Name:        validName,
			State:       normalizePM2State(rawState),
			RawState:    rawState,
			SubState:    strings.TrimSpace(e.PM2Env.Exec),
			Description: strings.TrimSpace(e.PM2Env.Exec),
			Supervisor:  SupervisorPM2,
			PID:         pid,
		})
	}
	return out
}

func normalizePM2State(state string) string {
	switch state {
	case "online":
		return "running"
	case "stopped":
		return "stopped"
	case "launching", "waiting restart":
		return "starting"
	case "stopping":
		return "stopping"
	case "errored", "one-launch-status":
		return "failed"
	default:
		return "unknown"
	}
}

// ParseServicesForSupervisor parses raw list-services output for any supported supervisor.
func ParseServicesForSupervisor(supervisor, output string) []RemoteService {
	switch NormalizeSupervisor(supervisor) {
	case SupervisorSystemd:
		return ParseSystemdUnits(output)
	case SupervisorSupervisord:
		return ParseSupervisorStatus(output)
	case SupervisorDockerCompose:
		return ParseDockerComposeServices(output)
	case SupervisorPM2:
		return ParsePM2Services(output)
	default:
		return []RemoteService{}
	}
}
