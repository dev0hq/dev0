package services

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/editors"
	"github.com/dev0hq/dev0/internal/winproc"
)

// SetRuntimeBinDirs registers a callback supplying managed runtime binary directories for watcher PATH.
func (m *Manager) SetRuntimeBinDirs(fn func() []string) {
	m.mu.Lock()
	m.runtimeBinDirs = fn
	m.mu.Unlock()
}

// StartWatcher launches a per-site watcher command inside its own Job Object.
func (m *Manager) StartWatcher(site, name, command, workDir string) (WatcherStatus, error) {
	id := strings.ToLower(site + ":" + name)
	if strings.TrimSpace(command) == "" {
		return WatcherStatus{}, fmt.Errorf("watcher command cannot be empty")
	}
	cleanWorkDir := strings.TrimSpace(workDir)
	if cleanWorkDir != "" {
		if isUNCOrDevicePath(cleanWorkDir) {
			return WatcherStatus{}, fmt.Errorf("UNC or device workDir is not allowed: %q", workDir)
		}
		cleanWorkDir = filepath.Clean(cleanWorkDir)
		if isUNCOrDevicePath(cleanWorkDir) {
			return WatcherStatus{}, fmt.Errorf("UNC or device workDir is not allowed: %q", workDir)
		}
		info, err := os.Stat(cleanWorkDir)
		if err != nil || !info.IsDir() {
			return WatcherStatus{}, fmt.Errorf("watcher workDir is not an accessible directory: %q", workDir)
		}
	}

	ws := WatcherStatus{
		ID:      id,
		Site:    site,
		Name:    name,
		Command: command,
		WorkDir: cleanWorkDir,
		Status:  "running",
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return WatcherStatus{}, fmt.Errorf("service manager is closed")
	}
	if existing, ok := m.watchers[id]; ok {
		if existing.starting {
			st := existing.spec
			m.mu.Unlock()
			return st, fmt.Errorf("watcher %q is already starting", id)
		}
		if existing.cmd != nil && existing.cmd.Process != nil {
			st := existing.spec
			m.mu.Unlock()
			return st, nil
		}
	}
	entry := &watcherEntry{
		spec:     ws,
		done:     make(chan struct{}),
		starting: true,
	}
	m.watchers[id] = entry
	fallbackJob := m.job
	m.mu.Unlock()

	fail := func(err error) (WatcherStatus, error) {
		m.mu.Lock()
		if m.watchers[id] == entry {
			delete(m.watchers, id)
		}
		m.mu.Unlock()
		close(entry.done)
		return WatcherStatus{}, err
	}

	cmd := exec.CommandContext(context.Background(), systemCmdExe(), systemCmdFlag(), command)
	winproc.ConfigureHiddenProcessGroup(cmd)
	m.mu.RLock()
	binFn := m.runtimeBinDirs
	m.mu.RUnlock()
	if binFn != nil {
		if dirs := binFn(); len(dirs) > 0 {
			cmd.Env = editors.MergePathEnv(os.Environ(), dirs)
		}
	}
	if cleanWorkDir != "" {
		cmd.Dir = cleanWorkDir
	}
	safeLogName := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_", "..", "_").Replace(id)
	logPath := filepath.Join(m.paths.LogsDir, "watcher-"+safeLogName+".log")
	m.mu.RLock()
	rotMaxBytes, rotKeep := m.logRotateSettingsLocked()
	m.mu.RUnlock()
	var lf *os.File
	if f, err := openServiceLogWithRotation(logPath, rotMaxBytes, rotKeep); err == nil {
		lf = f
		cmd.Stdout = lf
		cmd.Stderr = lf
	}
	defer func() {
		if lf != nil {
			_ = lf.Close()
		}
	}()

	watchJob, jobErr := winproc.NewJobObject()
	if jobErr != nil {
		m.log("watcher", "warn", fmt.Sprintf("per-watcher job unavailable for %s, using shared job: %v", id, jobErr))
	}

	startErr := cmd.Start()
	if lf != nil {
		_ = lf.Close()
		lf = nil
	}
	if startErr != nil {
		if watchJob != nil {
			_ = watchJob.Close()
		}
		return fail(startErr)
	}

	assignJob := watchJob
	if assignJob == nil {
		assignJob = fallbackJob
	}
	if err := assignJob.Assign(cmd); err != nil {
		m.log("watcher", "warn", fmt.Sprintf("job assign warning for %s: %v", id, err))
	}

	pid := cmd.Process.Pid
	ws.PID = pid

	m.mu.Lock()
	if m.closed || m.watchers[id] != entry {
		m.mu.Unlock()
		if watchJob != nil {
			_ = watchJob.Close()
		} else {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		close(entry.done)
		return WatcherStatus{}, fmt.Errorf("watcher %q start cancelled", id)
	}
	entry.starting = false
	entry.cmd = cmd
	entry.job = watchJob
	entry.startedAt = time.Now()
	entry.spec = ws
	m.wg.Add(1)
	m.mu.Unlock()

	m.log("watcher", "ok", fmt.Sprintf("started %s (%s) PID %d", id, command, pid))

	go func() {
		defer m.wg.Done()
		defer close(entry.done)
		err := cmd.Wait()
		m.mu.Lock()
		job := entry.job
		entry.job = nil
		if m.watchers[id] == entry && !entry.stopped {
			entry.spec.Status = "stopped"
			entry.spec.PID = 0
			entry.stoppedAt = time.Now()
			if err != nil {
				entry.spec.Status = "error"
				entry.spec.LastError = err.Error()
			}
			entry.cmd = nil
			m.pruneStoppedWatchersLocked()
		}
		m.mu.Unlock()
		if job != nil {
			_ = job.Close()
		}
	}()
	return ws, nil
}

// StopWatcher stops a running per-site watcher and its Job Object process tree.
func (m *Manager) StopWatcher(id string) error {
	m.mu.Lock()
	entry := m.watchers[id]
	if entry == nil {
		m.mu.Unlock()
		return nil
	}
	wasStarting := entry.starting
	entry.stopped = true
	entry.spec.Status = "stopped"
	entry.spec.PID = 0
	entry.stoppedAt = time.Now()
	cmd := entry.cmd
	job := entry.job
	entry.cmd = nil
	entry.job = nil
	if wasStarting {
		delete(m.watchers, id)
	} else {
		m.pruneStoppedWatchersLocked()
	}
	m.mu.Unlock()

	var err error
	if job != nil {
		err = job.Close()
	}
	if cmd != nil && cmd.Process != nil && (job == nil || err != nil) {
		if killErr := cmd.Process.Kill(); err == nil {
			err = killErr
		}
	}
	if (cmd != nil && cmd.Process != nil) || wasStarting {
		m.log("watcher", "info", fmt.Sprintf("stopped %s", id))
	}
	return err
}

func (m *Manager) pruneStoppedWatchersLocked() {
	type stoppedItem struct {
		id        string
		stoppedAt time.Time
	}
	var stopped []stoppedItem
	for id, w := range m.watchers {
		if w.starting || (w.cmd != nil && w.cmd.Process != nil) {
			continue
		}
		stopped = append(stopped, stoppedItem{id: id, stoppedAt: w.stoppedAt})
	}
	if len(stopped) <= maxStoppedWatchers {
		return
	}
	sort.Slice(stopped, func(i, j int) bool {
		return stopped[i].stoppedAt.Before(stopped[j].stoppedAt)
	})
	excess := len(stopped) - maxStoppedWatchers
	for i := 0; i < excess; i++ {
		delete(m.watchers, stopped[i].id)
	}
}

// ListWatchers returns statuses for all started/known watchers including live Job Object telemetry.
func (m *Manager) ListWatchers() []WatcherStatus {
	type sampleTarget struct {
		idx   int
		entry *watcherEntry
		job   *winproc.JobObject
	}
	m.mu.RLock()
	out := make([]WatcherStatus, 0, len(m.watchers))
	var toSample []sampleTarget
	for _, w := range m.watchers {
		idx := len(out)
		out = append(out, w.spec)
		if w.job != nil && w.spec.Status == "running" {
			toSample = append(toSample, sampleTarget{idx: idx, entry: w, job: w.job})
		}
	}
	m.mu.RUnlock()
	if len(toSample) > 0 {
		now := time.Now()
		for _, ts := range toSample {
			memMB, cpuPct, procs, hist := ts.entry.telemetry.sample(ts.job, now)
			out[ts.idx].MemoryMB = memMB
			out[ts.idx].CPUPercent = cpuPct
			out[ts.idx].ProcessCount = procs
			out[ts.idx].MemoryHistory = hist
		}
	}
	return out
}
