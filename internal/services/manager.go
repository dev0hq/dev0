package services

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/downloader"
	"github.com/dev0hq/dev0/internal/ports"
	"github.com/dev0hq/dev0/internal/winproc"
)

// ServiceStatus describes the live state of one managed service manifest.
type ServiceStatus struct {
	ID          string                      `json:"id"`
	Name        string                      `json:"name"`
	Category    string                      `json:"category"`
	Version     string                      `json:"version"`
	Source      string                      `json:"source"`
	BinaryPath  string                      `json:"binaryPath"`
	Ports       []int                       `json:"ports"`
	ActivePort  int                         `json:"activePort"`
	Status      string                      `json:"status"` // running, stopped, conflict, missing, error
	PID         int                         `json:"pid"`
	StartedAt   string                      `json:"startedAt,omitempty"`
	LastError   string                      `json:"lastError,omitempty"`
	BuiltIn     bool                        `json:"builtIn"`
	Enabled     bool                        `json:"enabled"`
	HealthProbe string                      `json:"healthProbe,omitempty"`
	DownloadURL string                      `json:"downloadUrl,omitempty"`
	Candidates  []downloader.DetectedBinary `json:"candidates"`
}

// WatcherStatus describes a per-site background command (queue:work, vite dev, air, etc.).
type WatcherStatus struct {
	ID        string `json:"id"`
	Site      string `json:"site"`
	Name      string `json:"name"`
	Command   string `json:"command"`
	WorkDir   string `json:"workDir"`
	Status    string `json:"status"` // running, stopped, error
	PID       int    `json:"pid"`
	LastError string `json:"lastError,omitempty"`
}

const (
	maxServiceLogBytes = 10 * 1024 * 1024
	maxStoppedWatchers = 50
	statusCacheTTL     = 1500 * time.Millisecond
	statusProbeWorkers = 8
)

type statusFlight struct {
	done chan struct{}
	res  []ServiceStatus
}

type procEntry struct {
	cmd       *exec.Cmd
	job       *winproc.JobObject
	done      chan struct{}
	starting  bool
	startedAt time.Time
	port      int
	binary    string
	source    string
}

type watcherEntry struct {
	spec      WatcherStatus
	cmd       *exec.Cmd
	job       *winproc.JobObject
	done      chan struct{}
	starting  bool
	stopped   bool
	startedAt time.Time
	stoppedAt time.Time
}

// LogSink receives lifecycle messages emitted by services and watchers.
type LogSink func(source, level, message string)

// Manager supervises manifest-driven services and per-site watchers inside Windows Job Objects.
type Manager struct {
	mu            sync.RWMutex
	wg            sync.WaitGroup
	closed        bool
	paths         config.Paths
	bindAddr      string
	manifests     []config.ServiceManifest
	scanner       *downloader.Scanner
	job           *winproc.JobObject
	procs         map[string]*procEntry
	watchers      map[string]*watcherEntry
	portOvrs      map[string]int
	binOvrs       map[string]string
	lastErr       map[string]string
	candidates    map[string][]downloader.DetectedBinary
	onLog         LogSink
	statusGen     atomic.Uint64
	statusCacheMu sync.Mutex
	statusCache   []ServiceStatus
	statusCacheAt time.Time
	statusCacheG  uint64
	statusFlight  *statusFlight
}

// NewManager initializes the service supervisor and Windows Job Object.
func NewManager(paths config.Paths, bindAddr string, manifests []config.ServiceManifest, onLog LogSink) (*Manager, error) {
	job, err := winproc.NewJobObject()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	m := &Manager{
		paths:      paths,
		bindAddr:   bindAddr,
		manifests:  manifests,
		scanner:    downloader.NewScanner(paths.RuntimesDir),
		job:        job,
		procs:      make(map[string]*procEntry),
		watchers:   make(map[string]*watcherEntry),
		portOvrs:   make(map[string]int),
		binOvrs:    make(map[string]string),
		lastErr:    make(map[string]string),
		candidates: make(map[string][]downloader.DetectedBinary),
		onLog:      onLog,
	}
	m.ScanRuntimes()
	return m, nil
}

func (m *Manager) log(src, lvl, msg string) {
	if m.onLog != nil {
		m.onLog(src, lvl, msg)
	}
}

func (m *Manager) invalidateStatusCache() {
	m.statusGen.Add(1)
}

func cloneServiceStatuses(in []ServiceStatus) []ServiceStatus {
	out := make([]ServiceStatus, len(in))
	copy(out, in)
	for i := range out {
		if len(out[i].Ports) > 0 {
			out[i].Ports = append([]int(nil), out[i].Ports...)
		}
		if len(out[i].Candidates) > 0 {
			out[i].Candidates = append([]downloader.DetectedBinary(nil), out[i].Candidates...)
		}
	}
	return out
}

// UpdateManifests replaces active service definitions and re-scans binaries.
func (m *Manager) UpdateManifests(manifests []config.ServiceManifest) {
	m.mu.Lock()
	m.manifests = manifests
	m.mu.Unlock()
	m.invalidateStatusCache()
	m.ScanRuntimes()
}

// ScanRuntimes refreshes detected binaries across all manifests.
func (m *Manager) ScanRuntimes() map[string][]downloader.DetectedBinary {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	m.mu.RUnlock()
	found := m.scanner.ScanAll(manifests)
	m.mu.Lock()
	m.candidates = found
	m.mu.Unlock()
	m.invalidateStatusCache()
	return found
}

// SetPortOverride changes the bound port for a service (e.g., resolving Redis 6379 -> 6380 conflict).
func (m *Manager) SetPortOverride(id string, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid port %d", port)
	}
	m.mu.Lock()
	m.portOvrs[id] = port
	m.lastErr[id] = ""
	m.mu.Unlock()
	m.invalidateStatusCache()
	m.log(id, "info", fmt.Sprintf("port reassigned to %d", port))
	return nil
}

func isUNCOrDevicePath(p string) bool {
	return strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//")
}

// SetBinaryOverride selects a specific detected binary version for a service.
func (m *Manager) SetBinaryOverride(id, binaryPath string) error {
	raw := strings.TrimSpace(binaryPath)
	if raw == "" {
		return fmt.Errorf("binary path cannot be empty")
	}
	if isUNCOrDevicePath(raw) {
		return fmt.Errorf("UNC or device binary paths are not allowed: %q", binaryPath)
	}
	clean := filepath.Clean(raw)
	if isUNCOrDevicePath(clean) {
		return fmt.Errorf("UNC or device binary paths are not allowed: %q", binaryPath)
	}
	if runtime.GOOS == "windows" {
		ext := strings.ToLower(filepath.Ext(clean))
		if ext != ".exe" && ext != ".com" {
			return fmt.Errorf("binary must be an executable (.exe or .com): %q", binaryPath)
		}
	}
	info, err := os.Stat(clean)
	if err != nil {
		return fmt.Errorf("binary not accessible: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return fmt.Errorf("binary path must be a regular file: %q", binaryPath)
	}
	m.mu.Lock()
	m.binOvrs[id] = clean
	m.mu.Unlock()
	m.invalidateStatusCache()
	m.log(id, "info", fmt.Sprintf("binary switched to %s", clean))
	return nil
}

// BinaryPaths returns unique non-empty resolved binary paths without probing TCP ports.
func (m *Manager) BinaryPaths() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[string]struct{}, len(m.manifests))
	out := make([]string, 0, len(m.manifests))
	for _, mf := range m.manifests {
		binPath := ""
		if proc := m.procs[mf.ID]; proc != nil && proc.binary != "" {
			binPath = proc.binary
		} else if ovr := m.binOvrs[mf.ID]; ovr != "" {
			binPath = ovr
		} else if cands := m.candidates[mf.ID]; len(cands) > 0 {
			binPath = cands[0].Path
		}
		if binPath == "" {
			continue
		}
		if _, dup := seen[binPath]; dup {
			continue
		}
		seen[binPath] = struct{}{}
		out = append(out, binPath)
	}
	return out
}

// ListStatuses computes current status, active port, conflicts, and binary candidates
// with a short TTL cache and singleflight coalescing across concurrent callers.
func (m *Manager) ListStatuses() []ServiceStatus {
	for {
		m.statusCacheMu.Lock()
		gen := m.statusGen.Load()
		if m.statusCache != nil && m.statusCacheG == gen && time.Since(m.statusCacheAt) < statusCacheTTL {
			out := cloneServiceStatuses(m.statusCache)
			m.statusCacheMu.Unlock()
			return out
		}
		if f := m.statusFlight; f != nil {
			m.statusCacheMu.Unlock()
			<-f.done
			if m.statusGen.Load() == gen {
				return cloneServiceStatuses(f.res)
			}
			continue
		}
		f := &statusFlight{done: make(chan struct{})}
		m.statusFlight = f
		m.statusCacheMu.Unlock()

		out := m.computeStatuses()

		m.statusCacheMu.Lock()
		if m.statusGen.Load() == gen {
			m.statusCache = out
			m.statusCacheAt = time.Now()
			m.statusCacheG = gen
		}
		f.res = out
		m.statusFlight = nil
		close(f.done)
		m.statusCacheMu.Unlock()
		return cloneServiceStatuses(out)
	}
}

func (m *Manager) computeStatuses() []ServiceStatus {
	m.mu.RLock()
	out := make([]ServiceStatus, 0, len(m.manifests))
	var toProbe []int
	for _, mf := range m.manifests {
		st, proc := m.serviceMetaLocked(mf)
		if proc != nil {
			if proc.starting {
				st.Status = "running"
				st.ActivePort = proc.port
				st.BinaryPath = proc.binary
				st.Source = proc.source
				out = append(out, st)
				continue
			}
			if proc.cmd != nil && proc.cmd.Process != nil {
				st.Status = "running"
				st.PID = proc.cmd.Process.Pid
				st.StartedAt = proc.startedAt.Format(time.RFC3339)
				st.ActivePort = proc.port
				st.BinaryPath = proc.binary
				st.Source = proc.source
				out = append(out, st)
				continue
			}
		}
		if st.BinaryPath == "" {
			st.Status = "missing"
			out = append(out, st)
			continue
		}
		if st.ActivePort > 0 {
			toProbe = append(toProbe, len(out))
		}
		out = append(out, st)
	}
	bindAddr := m.bindAddr
	m.mu.RUnlock()

	if len(toProbe) > 0 {
		openByIdx := make([]bool, len(out))
		if listening, err := ports.ListeningTCPPorts(); err == nil {
			for _, idx := range toProbe {
				openByIdx[idx] = listening[out[idx].ActivePort]
			}
		} else {
			workers := min(len(toProbe), statusProbeWorkers)
			jobs := make(chan int, len(toProbe))
			for _, idx := range toProbe {
				jobs <- idx
			}
			close(jobs)
			var wg sync.WaitGroup
			wg.Add(workers)
			for w := 0; w < workers; w++ {
				go func() {
					defer wg.Done()
					for idx := range jobs {
						openByIdx[idx] = IsPortOpen(bindAddr, out[idx].ActivePort, 120*time.Millisecond)
					}
				}()
			}
			wg.Wait()
		}
		for _, idx := range toProbe {
			if openByIdx[idx] {
				out[idx].Status = "conflict"
				if out[idx].LastError == "" {
					out[idx].LastError = fmt.Sprintf("Port %d is already in use on %s", out[idx].ActivePort, bindAddr)
				}
			}
		}
	}

	for i := range out {
		if out[i].Status != "" {
			continue
		}
		if out[i].LastError != "" {
			out[i].Status = "error"
		} else {
			out[i].Status = "stopped"
		}
	}
	return out
}

func (m *Manager) serviceMetaLocked(mf config.ServiceManifest) (ServiceStatus, *procEntry) {
	proc := m.procs[mf.ID]
	cands := append([]downloader.DetectedBinary(nil), m.candidates[mf.ID]...)
	ovrPort := m.portOvrs[mf.ID]
	ovrBin := m.binOvrs[mf.ID]
	errMsg := m.lastErr[mf.ID]

	port := 0
	if ovrPort > 0 {
		port = ovrPort
	} else if len(mf.DefaultPorts) > 0 {
		port = mf.DefaultPorts[0]
	}

	binPath := ovrBin
	source := "missing"
	ver := mf.Version
	if binPath != "" {
		source = "override"
	} else if len(cands) > 0 {
		binPath = cands[0].Path
		source = cands[0].Source
		if cands[0].Version != "" {
			ver = cands[0].Version
		}
	}

	st := ServiceStatus{
		ID:          mf.ID,
		Name:        mf.Name,
		Category:    mf.Category,
		Version:     ver,
		Source:      source,
		BinaryPath:  binPath,
		Ports:       mf.DefaultPorts,
		ActivePort:  port,
		BuiltIn:     mf.BuiltIn,
		Enabled:     mf.Enabled,
		HealthProbe: mf.HealthProbe,
		DownloadURL: mf.DownloadURL,
		Candidates:  cands,
		LastError:   errMsg,
	}
	return st, proc
}

func openServiceLog(logPath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, err
	}
	if info, err := os.Stat(logPath); err == nil && info.Size() > maxServiceLogBytes {
		backup := logPath + ".1"
		_ = os.Remove(backup)
		if err := os.Rename(logPath, backup); err != nil {
			if tf, terr := os.OpenFile(logPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644); terr == nil {
				return tf, nil
			}
		}
	}
	return os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
}

// Start launches a managed service using its rendered ArgsTemplate inside a per-service Job Object.
func (m *Manager) Start(id string) (ServiceStatus, error) {
	mf, ok := m.findManifest(id)
	if !ok {
		return ServiceStatus{}, fmt.Errorf("unknown service %q", id)
	}
	return m.startManifest(mf)
}

func (m *Manager) startManifest(mf config.ServiceManifest) (ServiceStatus, error) {
	id := mf.ID
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ServiceStatus{}, fmt.Errorf("service manager is closed")
	}
	st, existing := m.serviceMetaLocked(mf)
	if existing != nil {
		if existing.starting {
			st.Status = "running"
			st.ActivePort = existing.port
			st.BinaryPath = existing.binary
			st.Source = existing.source
			m.mu.Unlock()
			return st, fmt.Errorf("%s is already starting", mf.Name)
		}
		if existing.cmd != nil && existing.cmd.Process != nil {
			st.Status = "running"
			st.PID = existing.cmd.Process.Pid
			st.StartedAt = existing.startedAt.Format(time.RFC3339)
			st.ActivePort = existing.port
			st.BinaryPath = existing.binary
			st.Source = existing.source
			m.mu.Unlock()
			return st, nil
		}
	}
	if st.BinaryPath == "" {
		err := fmt.Errorf("%s binary not found; scan runtimes or install managed archive", mf.Name)
		m.lastErr[id] = err.Error()
		st.Status = "missing"
		st.LastError = err.Error()
		m.mu.Unlock()
		return st, err
	}
	entry := &procEntry{
		starting: true,
		done:     make(chan struct{}),
		port:     st.ActivePort,
		binary:   st.BinaryPath,
		source:   st.Source,
	}
	m.procs[id] = entry
	fallbackJob := m.job
	m.mu.Unlock()
	m.invalidateStatusCache()

	fail := func(status string, err error) (ServiceStatus, error) {
		m.mu.Lock()
		if m.procs[id] == entry {
			delete(m.procs, id)
			m.lastErr[id] = err.Error()
		}
		m.mu.Unlock()
		m.invalidateStatusCache()
		close(entry.done)
		st.Status = status
		st.LastError = err.Error()
		return st, err
	}

	if st.ActivePort > 0 && IsPortOpen(m.bindAddr, st.ActivePort, 150*time.Millisecond) {
		err := fmt.Errorf("port %d already occupied on %s", st.ActivePort, m.bindAddr)
		m.log(id, "warn", err.Error())
		return fail("conflict", err)
	}

	dataDir := filepath.Join(m.paths.RuntimesDir, id, "data")
	cfgDir := filepath.Join(m.paths.BaseDir, "conf", id)
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.MkdirAll(cfgDir, 0o755)

	ctxVars := map[string]string{
		"Port":       strconv.Itoa(st.ActivePort),
		"BindAddr":   m.bindAddr,
		"DataDir":    dataDir,
		"ConfigDir":  cfgDir,
		"ConfigFile": filepath.Join(cfgDir, id+".conf"),
		"LogsDir":    m.paths.LogsDir,
	}
	args, err := RenderArgs(mf.ArgsTemplate, ctxVars)
	if err != nil {
		return fail("error", err)
	}

	cmd := exec.Command(st.BinaryPath, args...)
	winproc.ConfigureHiddenProcessGroup(cmd)
	cmd.Dir = filepath.Dir(st.BinaryPath)
	if len(mf.Env) > 0 {
		cmd.Env = os.Environ()
		for k, v := range mf.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}

	var lf *os.File
	logPath := filepath.Join(m.paths.LogsDir, id+".log")
	if f, err := openServiceLog(logPath); err == nil {
		lf = f
		cmd.Stdout = lf
		cmd.Stderr = lf
	}
	defer func() {
		if lf != nil {
			_ = lf.Close()
		}
	}()

	svcJob, jobErr := winproc.NewJobObject()
	if jobErr != nil {
		m.log(id, "warn", fmt.Sprintf("per-service job unavailable, using shared job: %v", jobErr))
	}

	startErr := cmd.Start()
	if lf != nil {
		_ = lf.Close()
		lf = nil
	}
	if startErr != nil {
		if svcJob != nil {
			_ = svcJob.Close()
		}
		m.log(id, "err", fmt.Sprintf("failed to start %s: %v", mf.Name, startErr))
		return fail("error", startErr)
	}

	assignJob := svcJob
	if assignJob == nil {
		assignJob = fallbackJob
	}
	if err := assignJob.Assign(cmd); err != nil {
		m.log(id, "warn", fmt.Sprintf("job assign warning: %v", err))
	}

	startedAt := time.Now()
	pid := cmd.Process.Pid
	m.mu.Lock()
	if m.closed || m.procs[id] != entry {
		m.mu.Unlock()
		if svcJob != nil {
			_ = svcJob.Close()
		} else {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		close(entry.done)
		st.Status = "stopped"
		return st, fmt.Errorf("%s start cancelled", mf.Name)
	}
	entry.starting = false
	entry.cmd = cmd
	entry.job = svcJob
	entry.startedAt = startedAt
	m.lastErr[id] = ""
	m.wg.Add(1)
	m.mu.Unlock()
	m.invalidateStatusCache()

	m.log(id, "ok", fmt.Sprintf("started %s (PID %d) on %s:%d", mf.Name, pid, m.bindAddr, st.ActivePort))

	go func() {
		defer m.wg.Done()
		defer close(entry.done)
		waitErr := cmd.Wait()
		m.mu.Lock()
		job := entry.job
		entry.job = nil
		if m.procs[id] == entry {
			delete(m.procs, id)
			if waitErr != nil {
				m.lastErr[id] = waitErr.Error()
			}
		}
		m.mu.Unlock()
		m.invalidateStatusCache()
		if job != nil {
			_ = job.Close()
		}
		if waitErr != nil {
			m.log(id, "warn", fmt.Sprintf("%s exited: %v", mf.Name, waitErr))
		} else {
			m.log(id, "info", fmt.Sprintf("%s stopped", mf.Name))
		}
	}()

	st.Status = "running"
	st.PID = pid
	st.StartedAt = startedAt.Format(time.RFC3339)
	st.LastError = ""
	return st, nil
}

// Stop terminates a running managed service and its Job Object process tree cleanly.
func (m *Manager) Stop(id string) error {
	_, err := m.stopAndDone(id)
	return err
}

func (m *Manager) stopAndDone(id string) (<-chan struct{}, error) {
	m.mu.Lock()
	entry := m.procs[id]
	delete(m.procs, id)
	var (
		cmd  *exec.Cmd
		job  *winproc.JobObject
		done chan struct{}
		pid  int
	)
	if entry != nil {
		cmd = entry.cmd
		job = entry.job
		done = entry.done
		entry.cmd = nil
		entry.job = nil
		if cmd != nil && cmd.Process != nil {
			pid = cmd.Process.Pid
		}
	}
	m.mu.Unlock()
	if entry == nil {
		return nil, nil
	}
	m.invalidateStatusCache()
	var err error
	if job != nil {
		err = job.Close()
	}
	if cmd != nil && cmd.Process != nil && (job == nil || err != nil) {
		if killErr := cmd.Process.Kill(); err == nil {
			err = killErr
		}
	}
	if pid > 0 {
		m.log(id, "info", fmt.Sprintf("stopped %s (PID %d)", id, pid))
	}
	return done, err
}

// Restart stops then starts a service, waiting for exit completion up to 3 seconds.
func (m *Manager) Restart(id string) (ServiceStatus, error) {
	done, _ := m.stopAndDone(id)
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return m.Start(id)
}

// StartAll starts all enabled services that have detected binaries and free ports.
func (m *Manager) StartAll() []ServiceStatus {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	m.mu.RUnlock()

	for _, mf := range manifests {
		if !mf.Enabled {
			continue
		}
		m.mu.RLock()
		st, proc := m.serviceMetaLocked(mf)
		m.mu.RUnlock()
		if proc != nil || st.BinaryPath == "" || st.LastError != "" {
			continue
		}
		_, _ = m.startManifest(mf)
	}
	return m.ListStatuses()
}

// StopAll stops all running services and watchers.
func (m *Manager) StopAll() {
	m.mu.RLock()
	ids := make([]string, 0, len(m.procs))
	for id := range m.procs {
		ids = append(ids, id)
	}
	wIDs := make([]string, 0, len(m.watchers))
	for id := range m.watchers {
		wIDs = append(wIDs, id)
	}
	m.mu.RUnlock()
	for _, id := range ids {
		_ = m.Stop(id)
	}
	for _, id := range wIDs {
		_ = m.StopWatcher(id)
	}
}

// Close shuts down every managed daemon, releases Job Objects, and waits for wait goroutines.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	job := m.job
	m.job = nil
	m.mu.Unlock()

	m.StopAll()
	if job != nil {
		_ = job.Close()
	}

	waitDone := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
	}
}

func (m *Manager) findManifest(id string) (config.ServiceManifest, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, mf := range m.manifests {
		if mf.ID == id {
			return mf, true
		}
	}
	return config.ServiceManifest{}, false
}

func (m *Manager) setErr(id, msg string) {
	m.mu.Lock()
	m.lastErr[id] = msg
	m.mu.Unlock()
	m.invalidateStatusCache()
}
