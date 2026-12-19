package ports

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	portCmdTimeout  = 5 * time.Second
	portWaitDelay   = 2 * time.Second
	maxPortCmdBytes = 2 << 20 // 2 MiB
)

// PortOwner identifies the local OS process currently listening on a TCP port.
type PortOwner struct {
	Port        int    `json:"port"`
	PID         int    `json:"pid"`
	ProcessName string `json:"processName"`
	IsSelf      bool   `json:"isSelf"`
}

// ParseNetstatOutput parses Windows `netstat -ano -p tcp` output for LISTENING sockets.
func ParseNetstatOutput(output string, targets map[int]bool) map[int]int {
	owners := make(map[int]int)
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(strings.ToUpper(line), "TCP") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if strings.ToUpper(fields[3]) != "LISTENING" {
			continue
		}
		localAddr := fields[1]
		idx := strings.LastIndex(localAddr, ":")
		if idx < 0 || idx == len(localAddr)-1 {
			continue
		}
		port, err := strconv.Atoi(localAddr[idx+1:])
		if err != nil {
			continue
		}
		if len(targets) > 0 && !targets[port] {
			continue
		}
		pid, err := strconv.Atoi(fields[4])
		if err != nil || pid <= 0 {
			continue
		}
		if _, exists := owners[port]; !exists {
			owners[port] = pid
		}
	}
	return owners
}

// ParseTasklistCSV maps PID -> executable name from `tasklist /FO CSV /NH`.
func ParseTasklistCSV(output string) map[int]string {
	return parseTasklistCSVFiltered(output, nil)
}

func parseTasklistCSVFiltered(output string, wanted map[int]struct{}) map[int]string {
	out := make(map[int]string)
	r := csv.NewReader(strings.NewReader(output))
	r.FieldsPerRecord = -1
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out
		}
		if len(rec) < 2 {
			continue
		}
		pid, err := strconv.Atoi(strings.TrimSpace(rec[1]))
		if err != nil {
			continue
		}
		if len(wanted) > 0 {
			if _, ok := wanted[pid]; !ok {
				continue
			}
		}
		out[pid] = strings.TrimSpace(rec[0])
		if len(wanted) > 0 && len(out) == len(wanted) {
			break
		}
	}
	return out
}

// InspectPorts returns process ownership info for each requested TCP port that is currently listening.
func InspectPorts(ports []int, managedPIDs map[int]bool) map[int]PortOwner {
	result := make(map[int]PortOwner)
	if len(ports) == 0 || runtime.GOOS != "windows" {
		return result
	}
	targets := make(map[int]bool, len(ports))
	for _, p := range ports {
		if p > 0 {
			targets[p] = true
		}
	}
	nsCtx, nsCancel := context.WithTimeout(context.Background(), portCmdTimeout)
	defer nsCancel()
	nsOut := winproc.NewCappedBuffer(maxPortCmdBytes)
	cmd := exec.CommandContext(nsCtx, systemExe("netstat.exe"), "-ano", "-p", "tcp")
	cmd.WaitDelay = portWaitDelay
	winproc.ConfigureHiddenWindow(cmd)
	cmd.Stdout = nsOut
	if err := cmd.Run(); err != nil {
		return result
	}
	pidByPort := ParseNetstatOutput(nsOut.String(), targets)
	if len(pidByPort) == 0 {
		return result
	}

	wantedPIDs := make(map[int]struct{}, len(pidByPort))
	var onlyPID int
	for _, pid := range pidByPort {
		wantedPIDs[pid] = struct{}{}
		onlyPID = pid
	}

	// Windows tasklist ANDs multiple /FI flags, so filter via /FI only for a single unique PID;
	// for multiple PIDs, stream the single CSV response and keep only wanted PIDs.
	tlArgs := []string{"/FO", "CSV", "/NH"}
	if len(wantedPIDs) == 1 {
		tlArgs = append(tlArgs, "/FI", fmt.Sprintf("PID eq %d", onlyPID))
	}
	tlCtx, tlCancel := context.WithTimeout(context.Background(), portCmdTimeout)
	defer tlCancel()
	tlOut := winproc.NewCappedBuffer(maxPortCmdBytes)
	tl := exec.CommandContext(tlCtx, systemExe("tasklist.exe"), tlArgs...)
	tl.WaitDelay = portWaitDelay
	winproc.ConfigureHiddenWindow(tl)
	tl.Stdout = tlOut
	names := make(map[int]string, len(wantedPIDs))
	if err := tl.Run(); err == nil {
		names = parseTasklistCSVFiltered(tlOut.String(), wantedPIDs)
	}

	selfPID := os.Getpid()
	for port, pid := range pidByPort {
		name := names[pid]
		if name == "" {
			name = fmt.Sprintf("PID %d", pid)
		}
		result[port] = PortOwner{
			Port:        port,
			PID:         pid,
			ProcessName: name,
			IsSelf:      pid == selfPID || managedPIDs[pid],
		}
	}
	return result
}

// FindFreePort finds the first unused TCP port starting at preferred+1.
func FindFreePort(bindAddr string, preferred int) (int, error) {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	start := preferred + 1
	if start < 1025 {
		start = 8081
	}
	for p := start; p < start+200 && p <= 65535; p++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(bindAddr, strconv.Itoa(p)))
		if err == nil {
			_ = ln.Close()
			return p, nil
		}
	}
	return 0, fmt.Errorf("no free TCP port found near %d", preferred)
}

var criticalWindowsProcesses = map[string]struct{}{
	"system":       {},
	"registry":     {},
	"smss.exe":     {},
	"csrss.exe":    {},
	"wininit.exe":  {},
	"services.exe": {},
	"lsass.exe":    {},
	"winlogon.exe": {},
	"svchost.exe":  {},
	"dwm.exe":      {},
	"explorer.exe": {},
}

func isCriticalProcessName(name string) bool {
	_, ok := criticalWindowsProcesses[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

func lookupProcessName(pid int) string {
	if pid <= 0 || runtime.GOOS != "windows" {
		return ""
	}
	tlCtx, tlCancel := context.WithTimeout(context.Background(), portCmdTimeout)
	defer tlCancel()
	tlOut := winproc.NewCappedBuffer(maxPortCmdBytes)
	tl := exec.CommandContext(tlCtx, systemExe("tasklist.exe"), "/FO", "CSV", "/NH", "/FI", fmt.Sprintf("PID eq %d", pid))
	tl.WaitDelay = portWaitDelay
	winproc.ConfigureHiddenWindow(tl)
	tl.Stdout = tlOut
	if err := tl.Run(); err != nil {
		return ""
	}
	names := parseTasklistCSVFiltered(tlOut.String(), map[int]struct{}{pid: {}})
	return names[pid]
}

// KillPortOwner re-verifies the current listener on port matches expectedPID/expectedName
// and is neither self/managed nor a critical Windows process before terminating it.
func KillPortOwner(port, expectedPID int, expectedName string, protectedPIDs map[int]bool) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d", port)
	}
	if expectedPID <= 4 {
		return fmt.Errorf("refusing to terminate protected system PID %d", expectedPID)
	}
	if expectedPID == os.Getpid() || protectedPIDs[expectedPID] {
		return fmt.Errorf("refusing to terminate dev0-managed PID %d", expectedPID)
	}
	if expectedName != "" && isCriticalProcessName(expectedName) {
		return fmt.Errorf("refusing to terminate critical Windows process %q", expectedName)
	}
	owners := InspectPorts([]int{port}, protectedPIDs)
	owner, ok := owners[port]
	if !ok {
		return fmt.Errorf("no process is currently listening on port %d", port)
	}
	if owner.PID != expectedPID {
		return fmt.Errorf("port %d owner changed (expected PID %d, found PID %d)", port, expectedPID, owner.PID)
	}
	if owner.IsSelf {
		return fmt.Errorf("refusing to terminate dev0-managed PID %d", owner.PID)
	}
	if expectedName != "" && !strings.EqualFold(owner.ProcessName, expectedName) {
		return fmt.Errorf("port %d owner name mismatch (expected %q, found %q)", port, expectedName, owner.ProcessName)
	}
	if isCriticalProcessName(owner.ProcessName) {
		return fmt.Errorf("refusing to terminate critical Windows process %q", owner.ProcessName)
	}
	return KillPID(owner.PID, protectedPIDs)
}

// KillPID terminates a conflicting process with strict guardrails against system, critical, or self PIDs.
func KillPID(pid int, protectedPIDs map[int]bool) error {
	if pid <= 4 {
		return fmt.Errorf("refusing to terminate protected system PID %d", pid)
	}
	if pid == os.Getpid() || protectedPIDs[pid] {
		return fmt.Errorf("refusing to terminate dev0-managed PID %d", pid)
	}
	if name := lookupProcessName(pid); name != "" && isCriticalProcessName(name) {
		return fmt.Errorf("refusing to terminate critical Windows process %q (PID %d)", name, pid)
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer func() { _ = proc.Release() }()
	return proc.Kill()
}
