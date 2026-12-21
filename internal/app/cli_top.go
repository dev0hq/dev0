package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
)

// TopServiceRow summarizes one managed service entry in a --cli top snapshot.
type TopServiceRow struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Status       string  `json:"status"`
	PID          int     `json:"pid,omitempty"`
	ActivePort   int     `json:"activePort,omitempty"`
	MemoryMB     float64 `json:"memoryMb,omitempty"`
	CPUPercent   float64 `json:"cpuPercent,omitempty"`
	ProcessCount int     `json:"processCount,omitempty"`
	Uptime       string  `json:"uptime,omitempty"`
	Healthy      *bool   `json:"healthy,omitempty"`
}

// TopWatcherRow summarizes one per-site watcher entry in a --cli top snapshot.
type TopWatcherRow struct {
	ID         string  `json:"id"`
	Site       string  `json:"site"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	PID        int     `json:"pid,omitempty"`
	MemoryMB   float64 `json:"memoryMb,omitempty"`
	CPUPercent float64 `json:"cpuPercent,omitempty"`
}

// TopDaemonInfo reports reachability and runtime stats for the per-user dev0d daemon.
type TopDaemonInfo struct {
	Reachable     bool    `json:"reachable"`
	Endpoint      string  `json:"endpoint"`
	Version       string  `json:"version,omitempty"`
	PID           int     `json:"pid,omitempty"`
	UptimeSeconds int64   `json:"uptimeSeconds,omitempty"`
	Clients       int     `json:"clients,omitempty"`
	Subscribers   int     `json:"subscribers,omitempty"`
	MemoryAllocMB float64 `json:"memoryAllocMb,omitempty"`
	Error         string  `json:"error,omitempty"`
}

// TopSnapshot captures a point-in-time summary of services, watchers, daemon health,
// and resource usage for `--cli top`.
type TopSnapshot struct {
	Timestamp      string          `json:"timestamp"`
	AppVersion     string          `json:"appVersion"`
	Daemon         TopDaemonInfo   `json:"daemon"`
	Services       []TopServiceRow `json:"services"`
	Watchers       []TopWatcherRow `json:"watchers"`
	RunningCount   int             `json:"runningCount"`
	WatcherCount   int             `json:"watcherCount"`
	TotalMemoryMB  float64         `json:"totalMemoryMb"`
	TotalCPUPct    float64         `json:"totalCpuPercent"`
	TotalProcesses int             `json:"totalProcesses"`
	SelfMemAllocMB float64         `json:"selfMemAllocMb"`
	SelfMemSysMB   float64         `json:"selfMemSysMb"`
	SelfGoroutines int             `json:"selfGoroutines"`
}

// BuildTopSnapshot collects a TopSnapshot using the default per-user dev0d endpoint.
func BuildTopSnapshot(deps Deps) TopSnapshot {
	endpoint, err := daemon.DefaultEndpoint()
	if err != nil {
		snap := buildTopSnapshotCore(deps, time.Now().UTC())
		snap.Daemon = TopDaemonInfo{Reachable: false, Error: err.Error()}
		return snap
	}
	return BuildTopSnapshotWithEndpoint(deps, endpoint)
}

// BuildTopSnapshotWithEndpoint collects a TopSnapshot probing the supplied daemon IPC endpoint.
func BuildTopSnapshotWithEndpoint(deps Deps, endpoint string) TopSnapshot {
	now := time.Now().UTC()
	snap := buildTopSnapshotCore(deps, now)
	snap.Daemon = probeDaemonTop(endpoint)
	return snap
}

func buildTopSnapshotCore(deps Deps, now time.Time) TopSnapshot {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	snap := TopSnapshot{
		Timestamp:      now.Format(time.RFC3339),
		AppVersion:     AppVersion,
		Services:       []TopServiceRow{},
		Watchers:       []TopWatcherRow{},
		SelfMemAllocMB: float64(ms.Alloc) / (1024 * 1024),
		SelfMemSysMB:   float64(ms.Sys) / (1024 * 1024),
		SelfGoroutines: runtime.NumGoroutine(),
	}

	for _, st := range deps.ServiceStatuses() {
		row := TopServiceRow{
			ID:           st.ID,
			Name:         st.Name,
			Status:       st.Status,
			PID:          st.PID,
			ActivePort:   st.ActivePort,
			MemoryMB:     st.MemoryMB,
			CPUPercent:   st.CPUPercent,
			ProcessCount: st.ProcessCount,
			Uptime:       formatUptimeSince(st.StartedAt, now),
			Healthy:      st.Healthy,
		}
		if st.Status == "running" {
			snap.RunningCount++
			snap.TotalMemoryMB += st.MemoryMB
			snap.TotalCPUPct += st.CPUPercent
			if st.ProcessCount > 0 {
				snap.TotalProcesses += st.ProcessCount
			} else if st.PID > 0 {
				snap.TotalProcesses++
			}
		}
		snap.Services = append(snap.Services, row)
	}

	if deps.Host != nil {
		if modAny, ok := deps.Host.Get("services"); ok {
			if sm, ok := modAny.(*ServicesModule); ok {
				for _, w := range sm.ListWatchers() {
					row := TopWatcherRow{
						ID:         w.ID,
						Site:       w.Site,
						Name:       w.Name,
						Status:     w.Status,
						PID:        w.PID,
						MemoryMB:   w.MemoryMB,
						CPUPercent: w.CPUPercent,
					}
					if w.Status == "running" {
						snap.WatcherCount++
						snap.TotalMemoryMB += w.MemoryMB
						snap.TotalCPUPct += w.CPUPercent
						if w.ProcessCount > 0 {
							snap.TotalProcesses += w.ProcessCount
						} else if w.PID > 0 {
							snap.TotalProcesses++
						}
					}
					snap.Watchers = append(snap.Watchers, row)
				}
			}
		}
	}
	return snap
}

func probeDaemonTop(endpoint string) TopDaemonInfo {
	info := TopDaemonInfo{Endpoint: endpoint}
	if strings.TrimSpace(endpoint) == "" {
		info.Error = "empty daemon endpoint"
		return info
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
	defer cancel()
	client := daemon.NewClient(endpoint, daemon.DefaultDialTimeout)
	st, err := client.Status(ctx)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Reachable = true
	info.Version = st.Version
	info.PID = st.PID
	info.UptimeSeconds = st.UptimeSeconds
	info.Clients = st.Clients
	info.Subscribers = st.Subscribers
	info.MemoryAllocMB = st.MemoryAllocMB
	return info
}

func formatUptimeSince(startedAt string, now time.Time) string {
	if strings.TrimSpace(startedAt) == "" {
		return ""
	}
	t, err := time.Parse(time.RFC3339, startedAt)
	if err != nil {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	return formatCompactDuration(d)
}

func formatCompactDuration(d time.Duration) string {
	sec := int64(d.Seconds())
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
	}
	if sec < 86400 {
		return fmt.Sprintf("%dh%02dm", sec/3600, (sec%3600)/60)
	}
	return fmt.Sprintf("%dd%02dh", sec/86400, (sec%86400)/3600)
}

// FormatTopTable renders a TopSnapshot as a human-readable aligned table.
func FormatTopTable(snap TopSnapshot) string {
	var b strings.Builder
	daemonState := "unreachable"
	if snap.Daemon.Reachable {
		daemonState = fmt.Sprintf("running v%s pid=%d up=%s clients=%d subs=%d mem=%.1fMB",
			snap.Daemon.Version,
			snap.Daemon.PID,
			formatCompactDuration(time.Duration(snap.Daemon.UptimeSeconds)*time.Second),
			snap.Daemon.Clients,
			snap.Daemon.Subscribers,
			snap.Daemon.MemoryAllocMB,
		)
	}
	fmt.Fprintf(&b, "dev0 top (%s) | version=%s | daemon: %s\n", snap.Timestamp, snap.AppVersion, daemonState)
	fmt.Fprintf(&b, "services=%d running | watchers=%d running | procs=%d | rss=%.1fMB | cpu=%.1f%% | self=%.1fMB (%d goroutines)\n",
		snap.RunningCount, snap.WatcherCount, snap.TotalProcesses,
		snap.TotalMemoryMB, snap.TotalCPUPct, snap.SelfMemAllocMB, snap.SelfGoroutines,
	)

	if len(snap.Services) > 0 {
		b.WriteString("\nSERVICES\n")
		tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tSTATUS\tPID\tPORT\tMEM(MB)\tCPU(%)\tUPTIME\tHEALTH")
		for _, s := range snap.Services {
			health := "-"
			if s.Healthy != nil {
				if *s.Healthy {
					health = "ok"
				} else {
					health = "fail"
				}
			}
			uptime := s.Uptime
			if uptime == "" {
				uptime = "-"
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%d\t%.1f\t%.1f\t%s\t%s\n",
				s.ID, s.Status, s.PID, s.ActivePort, s.MemoryMB, s.CPUPercent, uptime, health)
		}
		_ = tw.Flush()
	}

	if len(snap.Watchers) > 0 {
		b.WriteString("\nWATCHERS\n")
		tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "ID\tSITE\tSTATUS\tPID\tMEM(MB)\tCPU(%)")
		for _, w := range snap.Watchers {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%.1f\t%.1f\n",
				w.ID, w.Site, w.Status, w.PID, w.MemoryMB, w.CPUPercent)
		}
		_ = tw.Flush()
	}

	return b.String()
}
