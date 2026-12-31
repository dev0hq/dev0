//go:build !windows

package winproc

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	maxJobMetricPIDs  = 64
	maxProcFileBytes  = 4096
	maxPSOutputBytes  = 64 << 10
	psMetricsTimeout  = 2 * time.Second
	defaultLinuxHZ    = 100
	defaultPageSize   = 4096
	nanosPerSecondInt = int64(time.Second)
)

// JobMetrics summarizes live resource consumption across processes inside a JobObject.
type JobMetrics struct {
	MemoryBytes  uint64
	CPUTimeNs    int64
	ProcessCount uint32
}

// Metrics aggregates RSS, CPU time, and active process count for tracked processes
// using /proc on Linux and ps on macOS.
func (j *JobObject) Metrics() (JobMetrics, error) {
	procs := j.snapshotProcs()
	if len(procs) == 0 {
		return JobMetrics{}, nil
	}

	switch runtime.GOOS {
	case "linux":
		return collectLinuxMetrics(procs), nil
	case "darwin":
		return collectDarwinMetrics(procs)
	default:
		var out JobMetrics
		for pid, pgid := range procs {
			if isProcessOrGroupAlive(pid, pgid) {
				out.ProcessCount++
			}
		}
		return out, nil
	}
}

func collectLinuxMetrics(procs map[int]int) JobMetrics {
	pgids := make(map[int]struct{})
	seen := make(map[int]struct{}, len(procs))
	pids := make([]int, 0, len(procs))
	for pid, pgid := range procs {
		if pid > 0 {
			seen[pid] = struct{}{}
			pids = append(pids, pid)
		}
		if pgid > 0 {
			pgids[pgid] = struct{}{}
		}
	}

	if len(pgids) > 0 && len(pids) < maxJobMetricPIDs {
		if entries, err := os.ReadDir("/proc"); err == nil {
			for _, ent := range entries {
				if len(pids) >= maxJobMetricPIDs {
					break
				}
				if !ent.IsDir() {
					continue
				}
				pid, err := strconv.Atoi(ent.Name())
				if err != nil || pid <= 0 {
					continue
				}
				if _, dup := seen[pid]; dup {
					continue
				}
				raw, err := readSmallFile(filepath.Join("/proc", ent.Name(), "stat"), maxProcFileBytes)
				if err != nil {
					continue
				}
				pgid, _, ok := parseLinuxProcStat(raw, defaultLinuxHZ)
				if ok {
					if _, match := pgids[pgid]; match {
						seen[pid] = struct{}{}
						pids = append(pids, pid)
					}
				}
			}
		}
	}

	pageSize := uint64(defaultPageSize)
	if ps := os.Getpagesize(); ps > 0 {
		pageSize = uint64(ps)
	}

	var out JobMetrics
	for i, pid := range pids {
		if i >= maxJobMetricPIDs {
			break
		}
		dir := filepath.Join("/proc", strconv.Itoa(pid))
		statRaw, err := readSmallFile(filepath.Join(dir, "stat"), maxProcFileBytes)
		if err != nil {
			continue
		}
		_, cpuNs, ok := parseLinuxProcStat(statRaw, defaultLinuxHZ)
		if !ok {
			continue
		}
		out.ProcessCount++
		out.CPUTimeNs += cpuNs

		if statmRaw, err := readSmallFile(filepath.Join(dir, "statm"), maxProcFileBytes); err == nil {
			if rss, ok := parseLinuxProcStatm(statmRaw, pageSize); ok {
				out.MemoryBytes += rss
			}
		}
	}
	return out
}

func collectDarwinMetrics(procs map[int]int) (JobMetrics, error) {
	pidStrs := make([]string, 0, len(procs))
	for pid := range procs {
		if pid <= 0 || len(pidStrs) >= maxJobMetricPIDs {
			continue
		}
		pidStrs = append(pidStrs, strconv.Itoa(pid))
	}
	if len(pidStrs) == 0 {
		return JobMetrics{}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), psMetricsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-o", "rss=,time=", "-p", strings.Join(pidStrs, ","))
	out := NewCappedBuffer(maxPSOutputBytes)
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	err := cmd.Run()
	raw := out.String()
	if strings.TrimSpace(raw) == "" {
		// ps exits non-zero when none of the PIDs are still running.
		_ = err
		return JobMetrics{}, nil
	}
	return parseDarwinPSOutput(raw), nil
}

func readSmallFile(path string, maxBytes int64) (string, error) {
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

// parseLinuxProcStat extracts the process group ID and combined user+system CPU time (ns)
// from a Linux /proc/<pid>/stat line, handling comm names with spaces or parentheses.
func parseLinuxProcStat(data string, clkTck int64) (pgid int, cpuTimeNs int64, ok bool) {
	end := strings.LastIndexByte(data, ')')
	if end < 0 || end+1 >= len(data) {
		return 0, 0, false
	}
	fields := strings.Fields(data[end+1:])
	// After ") ": [0]=state, [1]=ppid, [2]=pgrp, ..., [11]=utime, [12]=stime.
	if len(fields) < 13 {
		return 0, 0, false
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, 0, false
	}
	utime, err := strconv.ParseInt(fields[11], 10, 64)
	if err != nil || utime < 0 {
		return 0, 0, false
	}
	stime, err := strconv.ParseInt(fields[12], 10, 64)
	if err != nil || stime < 0 {
		return 0, 0, false
	}
	if clkTck <= 0 {
		clkTck = defaultLinuxHZ
	}
	ticks := utime + stime
	cpuNs := (ticks / clkTck) * nanosPerSecondInt
	cpuNs += ((ticks % clkTck) * nanosPerSecondInt) / clkTck
	return pgrp, cpuNs, true
}

// parseLinuxProcStatm extracts resident set size in bytes from a Linux /proc/<pid>/statm line.
func parseLinuxProcStatm(data string, pageSize uint64) (uint64, bool) {
	fields := strings.Fields(data)
	if len(fields) < 2 {
		return 0, false
	}
	residentPages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, false
	}
	if pageSize == 0 {
		pageSize = defaultPageSize
	}
	return residentPages * pageSize, true
}

// parseDarwinPSOutput aggregates output from `ps -o rss=,time= -p ...`.
func parseDarwinPSOutput(data string) JobMetrics {
	var out JobMetrics
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		rssKB, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		cpuNs, ok := parsePSTime(fields[1])
		if !ok {
			continue
		}
		out.MemoryBytes += rssKB * 1024
		out.CPUTimeNs += cpuNs
		out.ProcessCount++
	}
	return out
}

// parsePSTime parses POSIX ps elapsed/CPU time strings: [[dd-]hh:]mm:ss[.frac].
func parsePSTime(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var days int64
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		d, err := strconv.ParseInt(s[:dash], 10, 64)
		if err != nil || d < 0 {
			return 0, false
		}
		days = d
		s = s[dash+1:]
	}

	var fracNs int64
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		frac := s[dot+1:]
		s = s[:dot]
		if len(frac) > 9 {
			frac = frac[:9]
		}
		for len(frac) < 9 {
			frac += "0"
		}
		f, err := strconv.ParseInt(frac, 10, 64)
		if err != nil || f < 0 {
			return 0, false
		}
		fracNs = f
	}

	parts := strings.Split(s, ":")
	var hours, mins, secs int64
	var err error
	switch len(parts) {
	case 2:
		mins, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || mins < 0 {
			return 0, false
		}
		secs, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || secs < 0 {
			return 0, false
		}
	case 3:
		hours, err = strconv.ParseInt(parts[0], 10, 64)
		if err != nil || hours < 0 {
			return 0, false
		}
		mins, err = strconv.ParseInt(parts[1], 10, 64)
		if err != nil || mins < 0 {
			return 0, false
		}
		secs, err = strconv.ParseInt(parts[2], 10, 64)
		if err != nil || secs < 0 {
			return 0, false
		}
	default:
		return 0, false
	}

	totalSec := days*86400 + hours*3600 + mins*60 + secs
	return totalSec*nanosPerSecondInt + fracNs, true
}
