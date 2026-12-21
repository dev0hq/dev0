//go:build !windows

package ports

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var errUnsupportedPlatform = errors.New("unsupported platform")

const (
	tcpStateListenHex = "0A"
	maxProcNetBytes   = 2 << 20
	maxLsofBytes      = 2 << 20
	portProbeTimeout  = 5 * time.Second
	psNameTimeout     = 2 * time.Second
)

func systemExe(name string) string {
	return strings.TrimSuffix(name, ".exe")
}

func listeningTCPPortOwners() (map[int]int, error) {
	switch runtime.GOOS {
	case "linux":
		return linuxListeningTCPPortOwners()
	case "darwin":
		return darwinListeningTCPPortOwners()
	default:
		return nil, errUnsupportedPlatform
	}
}

func linuxListeningTCPPortOwners() (map[int]int, error) {
	inodeToPort := make(map[string]int)
	var readErrs int
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := readFileCapped(path, maxProcNetBytes)
		if err != nil {
			readErrs++
			continue
		}
		for inode, port := range parseProcNetTCP(data) {
			if _, exists := inodeToPort[inode]; !exists {
				inodeToPort[inode] = port
			}
		}
	}
	if readErrs == 2 {
		return nil, errors.New("unable to read /proc/net/tcp or /proc/net/tcp6")
	}
	if len(inodeToPort) == 0 {
		return map[int]int{}, nil
	}

	inodeToPID := make(map[string]int, len(inodeToPort))
	procEntries, err := os.ReadDir("/proc")
	if err != nil {
		return map[int]int{}, nil
	}
	for _, ent := range procEntries {
		if !ent.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || pid <= 0 {
			continue
		}
		fdDir := filepath.Join("/proc", ent.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			inode, ok := parseSocketInodeLink(target)
			if !ok {
				continue
			}
			if _, wanted := inodeToPort[inode]; wanted {
				if _, exists := inodeToPID[inode]; !exists {
					inodeToPID[inode] = pid
				}
			}
		}
	}
	return mergePortInodes(inodeToPort, inodeToPID), nil
}

func darwinListeningTCPPortOwners() (map[int]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), portProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcTn")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, _ := io.ReadAll(io.LimitReader(stdout, maxLsofBytes))
	runErr := cmd.Wait()
	owners := parseLsofOutput(string(data))
	if runErr != nil && len(owners) == 0 {
		return map[int]int{}, nil
	}
	return owners, nil
}

func lookupProcessNamePlatform(pid int) string {
	if pid <= 0 {
		return ""
	}
	switch runtime.GOOS {
	case "linux":
		data, err := readFileCapped(filepath.Join("/proc", strconv.Itoa(pid), "comm"), 256)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(data)
	case "darwin":
		ctx, cancel := context.WithTimeout(context.Background(), psNameTimeout)
		defer cancel()
		out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
		if err != nil {
			return ""
		}
		name := strings.TrimSpace(string(out))
		if name == "" {
			return ""
		}
		return filepath.Base(name)
	default:
		return ""
	}
}

func readFileCapped(path string, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// parseProcNetTCP parses /proc/net/tcp or /proc/net/tcp6 and maps listening socket inode -> port.
func parseProcNetTCP(data string) map[string]int {
	out := make(map[string]int)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		// Columns: sl local_address rem_address st tx_queue:rx_queue tr:tm->when retrnsmt uid timeout inode
		if len(fields) < 10 {
			continue
		}
		if fields[0] == "sl" || !strings.EqualFold(fields[3], tcpStateListenHex) {
			continue
		}
		colon := strings.LastIndexByte(fields[1], ':')
		if colon < 0 || colon+1 >= len(fields[1]) {
			continue
		}
		port64, err := strconv.ParseUint(fields[1][colon+1:], 16, 16)
		if err != nil || port64 == 0 {
			continue
		}
		inode := fields[9]
		if inode == "" || inode == "0" {
			continue
		}
		out[inode] = int(port64)
	}
	return out
}

// parseSocketInodeLink extracts the inode number from a Linux /proc/<pid>/fd symlink like "socket:[12345]".
func parseSocketInodeLink(target string) (string, bool) {
	if !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
		return "", false
	}
	inode := target[len("socket:[") : len(target)-1]
	if inode == "" {
		return "", false
	}
	return inode, true
}

func mergePortInodes(inodeToPort, inodeToPID map[string]int) map[int]int {
	owners := make(map[int]int)
	for inode, port := range inodeToPort {
		pid, ok := inodeToPID[inode]
		if !ok || pid <= 0 || port <= 0 {
			continue
		}
		if _, exists := owners[port]; !exists {
			owners[port] = pid
		}
	}
	return owners
}

// parseLsofOutput parses `lsof -nP -iTCP -sTCP:LISTEN -F pcTn` output into port -> pid.
func parseLsofOutput(data string) map[int]int {
	owners := make(map[int]int)
	currentPID := 0
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if pid, err := strconv.Atoi(line[1:]); err == nil && pid > 0 {
				currentPID = pid
			} else {
				currentPID = 0
			}
		case 'n':
			if currentPID <= 0 {
				continue
			}
			addr := line[1:]
			// Strip trailing " (LISTEN)" if present in non-F or mixed output.
			if idx := strings.IndexByte(addr, ' '); idx > 0 {
				addr = addr[:idx]
			}
			colon := strings.LastIndexByte(addr, ':')
			if colon < 0 || colon+1 >= len(addr) {
				continue
			}
			port, err := strconv.Atoi(addr[colon+1:])
			if err != nil || port <= 0 || port > 65535 {
				continue
			}
			if _, exists := owners[port]; !exists {
				owners[port] = currentPID
			}
		}
	}
	return owners
}
