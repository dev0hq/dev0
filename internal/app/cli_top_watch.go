package app

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"golang.org/x/term"
)

const (
	topWatchMaxSamples   = 24
	topWatchDefaultLines = 8
)

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

// TopWatchOptions configures the interactive `dev0 --cli top --watch` ANSI TUI.
type TopWatchOptions struct {
	Interval     time.Duration
	Out          io.Writer
	In           io.Reader
	SnapshotFn   func() TopSnapshot
	StartStopFn  func(id string, currentlyRunning bool) error
	RestartFn    func(id string) error
	TailLogFn    func(id string, limit int) []string
	UseAltScreen bool
}

// TopWatchState holds mutable interactive state between TUI frames.
type TopWatchState struct {
	Selected      int
	CPUHistory    []float64
	MemHistory    []float64
	TailServiceID string
	TailLines     []string
	StatusMsg     string
	Quitting      bool
}

// RecordSample appends the latest CPU and memory totals to the rolling sparkline rings.
func (st *TopWatchState) RecordSample(snap TopSnapshot) {
	st.CPUHistory = appendSparkSample(st.CPUHistory, snap.TotalCPUPct, topWatchMaxSamples)
	st.MemHistory = appendSparkSample(st.MemHistory, snap.TotalMemoryMB, topWatchMaxSamples)
	st.ClampSelection(len(snap.Services))
}

// ClampSelection keeps the selected row index within bounds of the services slice.
func (st *TopWatchState) ClampSelection(serviceCount int) {
	if serviceCount <= 0 {
		st.Selected = 0
		return
	}
	if st.Selected < 0 {
		st.Selected = 0
	}
	if st.Selected >= serviceCount {
		st.Selected = serviceCount - 1
	}
}

// SelectedService returns the currently highlighted service row, if any.
func (st *TopWatchState) SelectedService(snap TopSnapshot) (TopServiceRow, bool) {
	if len(snap.Services) == 0 {
		return TopServiceRow{}, false
	}
	st.ClampSelection(len(snap.Services))
	return snap.Services[st.Selected], true
}

func appendSparkSample(buf []float64, val float64, maxLen int) []float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < 0 {
		val = 0
	}
	buf = append(buf, val)
	if len(buf) > maxLen {
		buf = buf[len(buf)-maxLen:]
	}
	return buf
}

// RenderSparkline renders a compact Unicode sparkline (`▁`..`█`) for samples.
func RenderSparkline(samples []float64, width int) string {
	if width <= 0 {
		width = len(samples)
	}
	if len(samples) == 0 {
		return strings.Repeat("▁", width)
	}
	view := samples
	if len(view) > width {
		view = view[len(view)-width:]
	}
	maxVal := 0.0
	for _, v := range view {
		if v > maxVal {
			maxVal = v
		}
	}
	var b strings.Builder
	b.Grow(width * 3)
	for i := len(view); i < width; i++ {
		b.WriteRune(sparkBlocks[0])
	}
	for _, v := range view {
		idx := 0
		if maxVal > 0 {
			ratio := v / maxVal
			if ratio < 0 {
				ratio = 0
			}
			if ratio > 1 {
				ratio = 1
			}
			idx = int(math.Round(ratio * float64(len(sparkBlocks)-1)))
		}
		b.WriteRune(sparkBlocks[idx])
	}
	return b.String()
}

// RenderTopWatchFrame renders one complete ANSI terminal frame for `dev0 top --watch`.
func RenderTopWatchFrame(snap TopSnapshot, st *TopWatchState) string {
	if st == nil {
		st = &TopWatchState{}
	}
	st.ClampSelection(len(snap.Services))

	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")

	daemonState := "in-process (dev0d stopped)"
	if snap.Daemon.Reachable {
		daemonState = fmt.Sprintf("dev0d v%s pid=%d up=%s clients=%d mem=%.1fMB",
			snap.Daemon.Version,
			snap.Daemon.PID,
			formatCompactDuration(time.Duration(snap.Daemon.UptimeSeconds)*time.Second),
			snap.Daemon.Clients,
			snap.Daemon.MemoryAllocMB,
		)
	}

	fmt.Fprintf(&b, "\x1b[1mdev0 top --watch\x1b[0m  %s  |  %s\n", snap.Timestamp, daemonState)
	fmt.Fprintf(&b, "services: %d/%d running  |  watchers: %d  |  procs: %d  |  self: %.1fMB (%d goroutines)\n",
		snap.RunningCount, len(snap.Services), snap.WatcherCount, snap.TotalProcesses,
		snap.SelfMemAllocMB, snap.SelfGoroutines,
	)
	fmt.Fprintf(&b, "CPU %5.1f%%  %s    RAM %6.1fMB  %s\n",
		snap.TotalCPUPct, RenderSparkline(st.CPUHistory, topWatchMaxSamples),
		snap.TotalMemoryMB, RenderSparkline(st.MemHistory, topWatchMaxSamples),
	)

	b.WriteString("\n\x1b[1mSERVICES\x1b[0m\n")
	if len(snap.Services) == 0 {
		b.WriteString("  (no managed services discovered)\n")
	} else {
		tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  ID\tSTATUS\tPID\tPORT\tMEM(MB)\tCPU(%)\tUPTIME\tHEALTH")
		for i, s := range snap.Services {
			cursor := "  "
			if i == st.Selected {
				cursor = "> "
			}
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
			fmt.Fprintf(tw, "%s%s\t%s\t%d\t%d\t%.1f\t%.1f\t%s\t%s\n",
				cursor, s.ID, s.Status, s.PID, s.ActivePort, s.MemoryMB, s.CPUPercent, uptime, health)
		}
		_ = tw.Flush()
	}

	if len(snap.Watchers) > 0 {
		b.WriteString("\n\x1b[1mWATCHERS\x1b[0m\n")
		tw := tabwriter.NewWriter(&b, 0, 2, 2, ' ', 0)
		fmt.Fprintln(tw, "  ID\tSITE\tSTATUS\tPID\tMEM(MB)\tCPU(%)")
		for _, w := range snap.Watchers {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%d\t%.1f\t%.1f\n",
				w.ID, w.Site, w.Status, w.PID, w.MemoryMB, w.CPUPercent)
		}
		_ = tw.Flush()
	}

	if st.TailServiceID != "" {
		fmt.Fprintf(&b, "\n\x1b[1mLOGS (%s)\x1b[0m\n", st.TailServiceID)
		if len(st.TailLines) == 0 {
			b.WriteString("  (no recent log lines)\n")
		} else {
			for _, line := range st.TailLines {
				fmt.Fprintf(&b, "  %s\n", line)
			}
		}
	}

	if st.StatusMsg != "" {
		fmt.Fprintf(&b, "\n%s\n", st.StatusMsg)
	}
	b.WriteString("\n\x1b[2m[↑/↓ j/k] select  [s] start/stop  [r] restart  [l] tail logs  [q] quit\x1b[0m\n")
	return b.String()
}

// HandleTopWatchKey processes a single interactive key command and returns whether a refresh is needed.
func HandleTopWatchKey(key string, snap TopSnapshot, st *TopWatchState, opts TopWatchOptions) bool {
	if st == nil {
		return false
	}
	switch key {
	case "q", "Q", "\x03":
		st.Quitting = true
		return false
	case "j", "J", "DOWN":
		if len(snap.Services) > 0 && st.Selected < len(snap.Services)-1 {
			st.Selected++
		}
		return false
	case "k", "K", "UP":
		if st.Selected > 0 {
			st.Selected--
		}
		return false
	case "s", "S":
		row, ok := st.SelectedService(snap)
		if !ok {
			st.StatusMsg = "No service selected"
			return false
		}
		if opts.StartStopFn == nil {
			st.StatusMsg = "Service control unavailable"
			return false
		}
		running := strings.EqualFold(row.Status, "running")
		verb := "start"
		if running {
			verb = "stop"
		}
		if err := opts.StartStopFn(row.ID, running); err != nil {
			st.StatusMsg = fmt.Sprintf("%s %s failed: %v", verb, row.ID, err)
		} else {
			st.StatusMsg = fmt.Sprintf("requested %s on %s", verb, row.ID)
		}
		return true
	case "r", "R":
		row, ok := st.SelectedService(snap)
		if !ok {
			st.StatusMsg = "No service selected"
			return false
		}
		if opts.RestartFn == nil {
			st.StatusMsg = "Service restart unavailable"
			return false
		}
		if err := opts.RestartFn(row.ID); err != nil {
			st.StatusMsg = fmt.Sprintf("restart %s failed: %v", row.ID, err)
		} else {
			st.StatusMsg = fmt.Sprintf("restarted %s", row.ID)
		}
		return true
	case "l", "L":
		row, ok := st.SelectedService(snap)
		if !ok {
			st.StatusMsg = "No service selected"
			return false
		}
		if st.TailServiceID == row.ID {
			st.TailServiceID = ""
			st.TailLines = nil
			st.StatusMsg = "closed log tail"
			return false
		}
		st.TailServiceID = row.ID
		if opts.TailLogFn != nil {
			st.TailLines = opts.TailLogFn(row.ID, topWatchDefaultLines)
		} else {
			st.TailLines = nil
		}
		st.StatusMsg = fmt.Sprintf("tailing %s", row.ID)
		return false
	default:
		return false
	}
}

// RunTopWatch runs the interactive 1-second ANSI watch loop until the user quits or ctx cancels.
func RunTopWatch(ctx context.Context, opts TopWatchOptions) (TopSnapshot, error) {
	if opts.SnapshotFn == nil {
		return TopSnapshot{}, fmt.Errorf("top watch requires a snapshot provider")
	}
	if opts.Interval <= 0 {
		opts.Interval = time.Second
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	in := opts.In
	if in == nil {
		in = os.Stdin
	}

	// Put stdin into raw mode when attached to an interactive TTY so single keystrokes
	// (`s`, `r`, `l`, `q`, arrows) work without pressing Enter.
	if f, ok := in.(*os.File); ok {
		fd := int(f.Fd())
		if term.IsTerminal(fd) {
			if oldState, err := term.MakeRaw(fd); err == nil {
				defer func() { _ = term.Restore(fd, oldState) }()
			}
		}
	}

	if opts.UseAltScreen {
		_, _ = io.WriteString(out, "\x1b[?1049h\x1b[?25l")
		defer func() { _, _ = io.WriteString(out, "\x1b[?25h\x1b[?1049l") }()
	}

	keys := make(chan string, 16)
	go readTopWatchKeys(in, keys)

	st := &TopWatchState{}
	snap := opts.SnapshotFn()
	st.RecordSample(snap)
	_, _ = io.WriteString(out, RenderTopWatchFrame(snap, st))

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return snap, nil
		case key, ok := <-keys:
			if !ok {
				return snap, nil
			}
			refresh := HandleTopWatchKey(key, snap, st, opts)
			if st.Quitting {
				return snap, nil
			}
			if refresh {
				snap = opts.SnapshotFn()
				st.RecordSample(snap)
			}
			if st.TailServiceID != "" && opts.TailLogFn != nil {
				st.TailLines = opts.TailLogFn(st.TailServiceID, topWatchDefaultLines)
			}
			_, _ = io.WriteString(out, RenderTopWatchFrame(snap, st))
		case <-ticker.C:
			snap = opts.SnapshotFn()
			st.RecordSample(snap)
			if st.TailServiceID != "" && opts.TailLogFn != nil {
				st.TailLines = opts.TailLogFn(st.TailServiceID, topWatchDefaultLines)
			}
			_, _ = io.WriteString(out, RenderTopWatchFrame(snap, st))
		}
	}
}

func readTopWatchKeys(r io.Reader, out chan<- string) {
	defer close(out)
	buf := make([]byte, 16)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			for i := 0; i < n; i++ {
				b := buf[i]
				// #nosec G602 -- Guarded by i+2 < n above.
				if b == 0x1b && i+2 < n && buf[i+1] == '[' {
					// #nosec G602 -- Guarded by i+2 < n above.
					switch buf[i+2] {
					case 'A':
						out <- "UP"
						i += 2
						continue
					case 'B':
						out <- "DOWN"
						i += 2
						continue
					}
				}
				if b == '\r' || b == '\n' {
					continue
				}
				out <- string([]byte{b})
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *App) runTopWatchCLI(ctx context.Context) (TopSnapshot, error) {
	deps := Deps{Host: a.host}
	sm := a.servicesMod()
	if sm != nil {
		deps.ListServiceStatuses = sm.api.ListServices
	}
	opts := TopWatchOptions{
		Interval:     time.Second,
		Out:          os.Stdout,
		In:           os.Stdin,
		UseAltScreen: true,
		SnapshotFn: func() TopSnapshot {
			return BuildTopSnapshot(deps)
		},
		StartStopFn: func(id string, currentlyRunning bool) error {
			if sm == nil {
				return moduleDisabledError("services")
			}
			if currentlyRunning {
				return sm.api.StopService(id)
			}
			_, err := sm.api.StartService(id)
			return err
		},
		RestartFn: func(id string) error {
			if sm == nil {
				return moduleDisabledError("services")
			}
			_, err := sm.api.RestartService(id)
			return err
		},
		TailLogFn: func(id string, limit int) []string {
			return a.tailServiceLinesForTop(id, limit)
		},
	}
	return RunTopWatch(ctx, opts)
}

func (a *App) tailServiceLinesForTop(id string, limit int) []string {
	if ep, err := daemon.DefaultEndpoint(); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
		entries, dErr := daemon.NewClient(ep, daemon.DefaultDialTimeout).RecentLogs(ctx, id, limit)
		cancel()
		if dErr == nil && len(entries) > 0 {
			out := make([]string, 0, len(entries))
			for _, e := range entries {
				out = append(out, fmt.Sprintf("[%s] %s: %s", e.TS, e.Level, e.Message))
			}
			return out
		}
	}
	if a.host != nil {
		if modAny, ok := a.host.Get("logs"); ok {
			if lm, ok := modAny.(*LogsModule); ok {
				entries := lm.api.QueryLogsV2(logs.QueryV2Options{Source: id, Limit: limit}).Entries
				out := make([]string, 0, len(entries))
				for _, e := range entries {
					out = append(out, fmt.Sprintf("[%s] %s: %s", e.TS, e.Level, e.Message))
				}
				return out
			}
		}
	}
	return nil
}
