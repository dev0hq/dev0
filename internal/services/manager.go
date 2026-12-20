package services

import (
	"context"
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
	ID            string                      `json:"id"`
	Name          string                      `json:"name"`
	Category      string                      `json:"category"`
	Version       string                      `json:"version"`
	Source        string                      `json:"source"`
	BinaryPath    string                      `json:"binaryPath"`
	Ports         []int                       `json:"ports"`
	ActivePort    int                         `json:"activePort"`
	Status        string                      `json:"status"` // running, stopped, conflict, missing, error
	PID           int                         `json:"pid"`
	StartedAt     string                      `json:"startedAt,omitempty"`
	LastError     string                      `json:"lastError,omitempty"`
	BuiltIn       bool                        `json:"builtIn"`
	Enabled       bool                        `json:"enabled"`
	HealthProbe   string                      `json:"healthProbe,omitempty"`
	Healthy       *bool                       `json:"healthy,omitempty"`
	DependsOn     []string                    `json:"dependsOn,omitempty"`
	RestartPolicy string                      `json:"restartPolicy,omitempty"`
	AutoStart     *bool                       `json:"autoStart,omitempty"`
	DownloadURL   string                      `json:"downloadUrl,omitempty"`
	MemoryMB      float64                     `json:"memoryMb,omitempty"`
	CPUPercent    float64                     `json:"cpuPercent,omitempty"`
	ProcessCount  int                         `json:"processCount,omitempty"`
	MemoryHistory []float64                   `json:"memoryHistory,omitempty"`
	Candidates    []downloader.DetectedBinary `json:"candidates"`
}

// WatcherStatus describes a per-site background command (queue:work, vite dev, air, etc.).
type WatcherStatus struct {
	ID            string    `json:"id"`
	Site          string    `json:"site"`
	Name          string    `json:"name"`
	Command       string    `json:"command"`
	WorkDir       string    `json:"workDir"`
	Status        string    `json:"status"` // running, stopped, error
	PID           int       `json:"pid"`
	MemoryMB      float64   `json:"memoryMb,omitempty"`
	CPUPercent    float64   `json:"cpuPercent,omitempty"`
	ProcessCount  int       `json:"processCount,omitempty"`
	MemoryHistory []float64 `json:"memoryHistory,omitempty"`
	LastError     string    `json:"lastError,omitempty"`
}

const (
	maxServiceLogBytes  = 10 * 1024 * 1024
	maxStoppedWatchers  = 50
	statusCacheTTL      = 1500 * time.Millisecond
	statusProbeWorkers  = 8
	defaultStopTimeout  = 5 * time.Second
	maxAutoRestarts     = 5
	stableRunResetAfter = 60 * time.Second
)

var restartBackoffBase = time.Second

type statusFlight struct {
	done chan struct{}
	res  []ServiceStatus
}

type procEntry struct {
	cmd       *exec.Cmd
	job       *winproc.JobObject
	done      chan struct{}
	starting  bool
	stopping  bool
	startedAt time.Time
	port      int
	port2     int
	binary    string
	source    string
	gen       uint64
	telemetry telemetryState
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
	telemetry telemetryState
}

// LogSink receives lifecycle messages emitted by services and watchers.
type LogSink func(source, level, message string)

// StateCallback receives asynchronous service lifecycle transitions (crashed, restarted, restart-exhausted).
type StateCallback func(id, event, detail string)

// Manager supervises manifest-driven services and per-site watchers inside Windows Job Objects.
type Manager struct {
	mu             sync.RWMutex
	wg             sync.WaitGroup
	stopCh         chan struct{}
	closed         bool
	paths          config.Paths
	bindAddr       string
	manifests      []config.ServiceManifest
	scanner        *downloader.Scanner
	job            *winproc.JobObject
	procs          map[string]*procEntry
	phpPools       map[string]*procEntry
	poolErrs       map[string]string
	watchers       map[string]*watcherEntry
	portOvrs       map[string]int
	binOvrs        map[string]string
	lastErr        map[string]string
	stopGen        map[string]uint64
	restarts       map[string]int
	candidates     map[string][]downloader.DetectedBinary
	logRotateMaxMB int
	logRotateKeep  int
	onLog          LogSink
	onState        StateCallback
	runtimeBinDirs func() []string
	statusGen      atomic.Uint64
	statusCacheMu  sync.Mutex
	statusCache    []ServiceStatus
	statusCacheAt  time.Time
	statusCacheG   uint64
	statusFlight   *statusFlight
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
		stopCh:         make(chan struct{}),
		paths:          paths,
		bindAddr:       bindAddr,
		manifests:      manifests,
		scanner:        downloader.NewScanner(paths.RuntimesDir),
		job:            job,
		procs:          make(map[string]*procEntry),
		phpPools:       make(map[string]*procEntry),
		poolErrs:       make(map[string]string),
		watchers:       make(map[string]*watcherEntry),
		portOvrs:       make(map[string]int),
		binOvrs:        make(map[string]string),
		lastErr:        make(map[string]string),
		stopGen:        make(map[string]uint64),
		restarts:       make(map[string]int),
		candidates:     make(map[string][]downloader.DetectedBinary),
		logRotateMaxMB: defaultLogRotateMB,
		logRotateKeep:  defaultLogRotateKeep,
		onLog:          onLog,
	}
	m.ScanRuntimes()
	return m, nil
}

// SetOnStateChange registers a callback invoked on unexpected exits and auto-restarts.
func (m *Manager) SetOnStateChange(fn StateCallback) {
	m.mu.Lock()
	m.onState = fn
	m.mu.Unlock()
}

func (m *Manager) notifyState(id, event, detail string) {
	m.mu.RLock()
	fn := m.onState
	m.mu.RUnlock()
	if fn != nil {
		fn(id, event, detail)
	}
}

// SetBindAddress updates the loopback address used when rendering service args and probing ports.
func (m *Manager) SetBindAddress(bindAddr string) error {
	validated, err := config.ValidateLoopbackBindAddress(bindAddr)
	if err != nil {
		return err
	}
	m.mu.Lock()
	changed := m.bindAddr != validated
	m.bindAddr = validated
	m.mu.Unlock()
	if changed {
		m.invalidateStatusCache()
		m.log("services", "info", fmt.Sprintf("bind address updated to %s (restart running services to apply)", validated))
	}
	return nil
}

// LoadOverrides applies persisted port and binary overrides during initialization,
// logging warnings for binaries that are no longer accessible instead of failing startup.
func (m *Manager) LoadOverrides(ports map[string]int, binaries map[string]string) {
	for id, port := range ports {
		if port >= 1 && port <= 65535 {
			m.mu.Lock()
			m.portOvrs[id] = port
			m.mu.Unlock()
		}
	}
	for id, bin := range binaries {
		if err := m.SetBinaryOverride(id, bin); err != nil {
			m.log(id, "warn", fmt.Sprintf("ignored persisted binary override %q: %v", bin, err))
		}
	}
	m.invalidateStatusCache()
}

// SyncOverrides reconciles manager overrides with an updated config snapshot without noisy duplicate logs.
func (m *Manager) SyncOverrides(ports map[string]int, binaries map[string]string) {
	m.mu.Lock()
	changed := false
	for id := range m.portOvrs {
		if _, keep := ports[id]; !keep {
			delete(m.portOvrs, id)
			changed = true
		}
	}
	for id, port := range ports {
		if port >= 1 && port <= 65535 && m.portOvrs[id] != port {
			m.portOvrs[id] = port
			changed = true
		}
	}
	for id := range m.binOvrs {
		if _, keep := binaries[id]; !keep {
			delete(m.binOvrs, id)
			changed = true
		}
	}
	m.mu.Unlock()
	for id, bin := range binaries {
		m.mu.RLock()
		cur := m.binOvrs[id]
		m.mu.RUnlock()
		if filepath.Clean(cur) == filepath.Clean(bin) {
			continue
		}
		if err := m.SetBinaryOverride(id, bin); err != nil {
			m.log(id, "warn", fmt.Sprintf("ignored binary override %q: %v", bin, err))
		} else {
			changed = true
		}
	}
	if changed {
		m.invalidateStatusCache()
	}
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
		if len(out[i].DependsOn) > 0 {
			out[i].DependsOn = append([]string(nil), out[i].DependsOn...)
		}
		if out[i].AutoStart != nil {
			v := *out[i].AutoStart
			out[i].AutoStart = &v
		}
		if out[i].Healthy != nil {
			v := *out[i].Healthy
			out[i].Healthy = &v
		}
		if len(out[i].MemoryHistory) > 0 {
			out[i].MemoryHistory = append([]float64(nil), out[i].MemoryHistory...)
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
	type healthTarget struct {
		idx   int
		probe string
	}
	type telemetryTarget struct {
		idx   int
		entry *procEntry
		job   *winproc.JobObject
	}
	m.mu.RLock()
	bindAddr := m.bindAddr
	out := make([]ServiceStatus, 0, len(m.manifests))
	var toProbe []int
	var toHealth []healthTarget
	var toSample []telemetryTarget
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
				if proc.job != nil {
					toSample = append(toSample, telemetryTarget{idx: len(out), entry: proc, job: proc.job})
				}
				if mf.HealthProbe != "" {
					vars := m.templateVars(mf, proc.port, bindAddr)
					rendered := renderProbe(mf.HealthProbe, vars)
					st.HealthProbe = rendered
					toHealth = append(toHealth, healthTarget{idx: len(out), probe: rendered})
				}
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

	if len(toHealth) > 0 {
		workers := min(len(toHealth), statusProbeWorkers)
		jobs := make(chan healthTarget, len(toHealth))
		for _, ht := range toHealth {
			jobs <- ht
		}
		close(jobs)
		var wg sync.WaitGroup
		wg.Add(workers)
		for w := 0; w < workers; w++ {
			go func() {
				defer wg.Done()
				for ht := range jobs {
					ok := ProbeHealth(ht.probe, bindAddr, 150*time.Millisecond)
					out[ht.idx].Healthy = &ok
				}
			}()
		}
		wg.Wait()
	}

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
		ID:            mf.ID,
		Name:          mf.Name,
		Category:      mf.Category,
		Version:       ver,
		Source:        source,
		BinaryPath:    binPath,
		Ports:         mf.DefaultPorts,
		ActivePort:    port,
		BuiltIn:       mf.BuiltIn,
		Enabled:       mf.Enabled,
		HealthProbe:   renderProbe(mf.HealthProbe, m.templateVars(mf, port, m.bindAddr)),
		DependsOn:     append([]string(nil), mf.DependsOn...),
		RestartPolicy: mf.RestartPolicy,
		DownloadURL:   mf.DownloadURL,
		Candidates:    cands,
		LastError:     errMsg,
	}
	if mf.AutoStart != nil {
		v := *mf.AutoStart
		st.AutoStart = &v
	}
	return st, proc
}

func formatListenHost(bindAddr string) string {
	if strings.Contains(bindAddr, ":") {
		return "[" + bindAddr + "]"
	}
	return bindAddr
}

func (m *Manager) templateVars(mf config.ServiceManifest, port int, bindAddr string) map[string]string {
	if strings.TrimSpace(bindAddr) == "" {
		bindAddr = "127.0.0.1"
	}
	port2 := 0
	if len(mf.DefaultPorts) > 1 {
		port2 = mf.DefaultPorts[1]
	}
	dataDir := filepath.Join(m.paths.RuntimesDir, mf.ID, "data")
	cfgDir := filepath.Join(m.paths.BaseDir, "conf", mf.ID)
	return map[string]string{
		"Port":       strconv.Itoa(port),
		"Port2":      strconv.Itoa(port2),
		"BindAddr":   bindAddr,
		"ListenHost": formatListenHost(bindAddr),
		"DataDir":    dataDir,
		"ConfigDir":  cfgDir,
		"ConfigFile": filepath.Join(cfgDir, mf.ID+".conf"),
		"LogsDir":    m.paths.LogsDir,
	}
}

func renderProbe(probe string, vars map[string]string) string {
	if probe == "" || !strings.Contains(probe, "{{") {
		return probe
	}
	return strings.NewReplacer(
		"{{.ListenHost}}", vars["ListenHost"],
		"{{.BindAddr}}", vars["BindAddr"],
		"{{.Port}}", vars["Port"],
		"{{.Port2}}", vars["Port2"],
	).Replace(probe)
}

func shouldAutoStart(mf config.ServiceManifest) bool {
	if mf.AutoStart != nil {
		return *mf.AutoStart
	}
	return mf.Enabled
}

// topologicalOrder sorts manifests so dependencies appear before dependents using deterministic Kahn ordering.
func topologicalOrder(manifests []config.ServiceManifest) ([]config.ServiceManifest, error) {
	if len(manifests) <= 1 {
		return append([]config.ServiceManifest(nil), manifests...), nil
	}
	idxByID := make(map[string]int, len(manifests))
	for i, mf := range manifests {
		idxByID[mf.ID] = i
	}
	indegree := make([]int, len(manifests))
	dependents := make([][]int, len(manifests))
	for i, mf := range manifests {
		seen := make(map[string]struct{}, len(mf.DependsOn))
		for _, depID := range mf.DependsOn {
			depIdx, ok := idxByID[depID]
			if !ok || depIdx == i {
				continue
			}
			if _, dup := seen[depID]; dup {
				continue
			}
			seen[depID] = struct{}{}
			indegree[i]++
			dependents[depIdx] = append(dependents[depIdx], i)
		}
	}
	placed := make([]bool, len(manifests))
	out := make([]config.ServiceManifest, 0, len(manifests))
	for len(out) < len(manifests) {
		pick := -1
		for i := range manifests {
			if !placed[i] && indegree[i] == 0 {
				pick = i
				break
			}
		}
		if pick == -1 {
			return append([]config.ServiceManifest(nil), manifests...), fmt.Errorf("cyclic dependsOn detected among services")
		}
		placed[pick] = true
		out = append(out, manifests[pick])
		for _, nextIdx := range dependents[pick] {
			indegree[nextIdx]--
		}
	}
	return out, nil
}

// Start launches a managed service using its rendered ArgsTemplate inside a per-service Job Object.
func (m *Manager) Start(id string) (ServiceStatus, error) {
	mf, ok := m.findManifest(id)
	if !ok {
		return ServiceStatus{}, fmt.Errorf("unknown service %q", id)
	}
	m.mu.Lock()
	m.stopGen[id]++
	gen := m.stopGen[id]
	m.restarts[id] = 0
	m.mu.Unlock()
	return m.startManifestWithGen(mf, gen, true)
}

func (m *Manager) startManifest(mf config.ServiceManifest) (ServiceStatus, error) {
	m.mu.Lock()
	m.stopGen[mf.ID]++
	gen := m.stopGen[mf.ID]
	m.restarts[mf.ID] = 0
	m.mu.Unlock()
	return m.startManifestWithGen(mf, gen, true)
}

func (m *Manager) startManifestWithGen(mf config.ServiceManifest, gen uint64, manual bool) (ServiceStatus, error) {
	id := mf.ID
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return ServiceStatus{}, fmt.Errorf("service manager is closed")
	}
	if !manual && m.stopGen[id] != gen {
		m.mu.Unlock()
		return ServiceStatus{ID: id, Status: "stopped"}, nil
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
	bindAddr := m.bindAddr
	port2 := 0
	if len(mf.DefaultPorts) > 1 {
		port2 = mf.DefaultPorts[1]
	}
	entry := &procEntry{
		starting: true,
		done:     make(chan struct{}),
		port:     st.ActivePort,
		port2:    port2,
		binary:   st.BinaryPath,
		source:   st.Source,
		gen:      gen,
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

	if st.ActivePort > 0 && IsPortOpen(bindAddr, st.ActivePort, 150*time.Millisecond) {
		err := fmt.Errorf("port %d already occupied on %s", st.ActivePort, bindAddr)
		m.log(id, "warn", err.Error())
		return fail("conflict", err)
	}

	ctxVars := m.templateVars(mf, st.ActivePort, bindAddr)
	_ = os.MkdirAll(ctxVars["DataDir"], 0o755)
	_ = os.MkdirAll(ctxVars["ConfigDir"], 0o755)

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
	m.mu.RLock()
	rotMaxBytes, rotKeep := m.logRotateSettingsLocked()
	m.mu.RUnlock()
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

	m.log(id, "ok", fmt.Sprintf("started %s (PID %d) on %s:%d", mf.Name, pid, bindAddr, st.ActivePort))

	go func() {
		defer m.wg.Done()
		defer close(entry.done)
		waitErr := cmd.Wait()
		ranFor := time.Since(startedAt)

		var (
			job            *winproc.JobObject
			wasStopping    bool
			isClosed       bool
			shouldRestart  bool
			exhausted      bool
			attempt        int
			backoff        time.Duration
			latestManifest config.ServiceManifest
		)
		m.mu.Lock()
		job = entry.job
		entry.job = nil
		wasStopping = entry.stopping
		isClosed = m.closed
		if m.procs[id] == entry {
			delete(m.procs, id)
			if waitErr != nil && !wasStopping {
				m.lastErr[id] = waitErr.Error()
			}
		}
		if !isClosed && !wasStopping && m.stopGen[id] == entry.gen {
			latestManifest = mf
			for _, cur := range m.manifests {
				if cur.ID == id {
					latestManifest = cur
					break
				}
			}
			policy := strings.ToLower(strings.TrimSpace(latestManifest.RestartPolicy))
			wantsRestart := policy == "always" || (policy == "on-failure" && waitErr != nil)
			if ranFor >= stableRunResetAfter {
				m.restarts[id] = 0
			}
			if wantsRestart {
				if m.restarts[id] < maxAutoRestarts {
					m.restarts[id]++
					attempt = m.restarts[id]
					backoff = min(30*time.Second, restartBackoffBase*time.Duration(1<<uint(attempt-1)))
					shouldRestart = true
					m.wg.Add(1)
				} else {
					exhausted = true
				}
			}
		}
		m.mu.Unlock()
		m.invalidateStatusCache()
		if job != nil {
			_ = job.Close()
		}
		if waitErr != nil && !wasStopping {
			m.log(id, "warn", fmt.Sprintf("%s exited unexpectedly: %v", mf.Name, waitErr))
			if !isClosed {
				m.notifyState(id, "crashed", fmt.Sprintf("%s exited unexpectedly: %v", mf.Name, waitErr))
			}
		} else if waitErr != nil {
			m.log(id, "info", fmt.Sprintf("%s stopped (%v)", mf.Name, waitErr))
		} else {
			m.log(id, "info", fmt.Sprintf("%s stopped", mf.Name))
			if !wasStopping && !isClosed {
				m.notifyState(id, "crashed", fmt.Sprintf("%s exited unexpectedly", mf.Name))
			}
		}
		if exhausted {
			m.log(id, "err", fmt.Sprintf("%s reached max auto-restarts (%d); giving up", mf.Name, maxAutoRestarts))
			m.notifyState(id, "restart-exhausted", fmt.Sprintf("%s stopped after %d restart attempts", mf.Name, maxAutoRestarts))
		}
		if shouldRestart {
			m.log(id, "info", fmt.Sprintf("scheduling auto-restart for %s (attempt %d/%d in %s)", mf.Name, attempt, maxAutoRestarts, backoff))
			gen := entry.gen
			go func() {
				defer m.wg.Done()
				timer := time.NewTimer(backoff)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-m.stopCh:
					return
				}
				m.mu.RLock()
				cancelled := m.closed || m.stopGen[id] != gen
				m.mu.RUnlock()
				if cancelled {
					return
				}
				if _, err := m.startManifestWithGen(latestManifest, gen, false); err != nil {
					m.log(id, "err", fmt.Sprintf("auto-restart failed for %s: %v", mf.Name, err))
					return
				}
				m.notifyState(id, "restarted", fmt.Sprintf("%s auto-restarted (attempt %d/%d)", mf.Name, attempt, maxAutoRestarts))
			}()
		}
	}()

	st.Status = "running"
	st.PID = pid
	st.StartedAt = startedAt.Format(time.RFC3339)
	st.LastError = ""
	return st, nil
}

// Stop gracefully stops a running managed service before falling back to Job Object termination.
func (m *Manager) Stop(id string) error {
	_, err := m.stopAndDone(id)
	return err
}

func (m *Manager) stopTimeoutFor(mf config.ServiceManifest) time.Duration {
	if mf.StopTimeoutSec > 0 && mf.StopTimeoutSec <= 30 {
		return time.Duration(mf.StopTimeoutSec) * time.Second
	}
	return defaultStopTimeout
}

func (m *Manager) runGracefulStop(mf config.ServiceManifest, binaryPath string, port int, bindAddr string, timeout time.Duration) bool {
	if len(mf.StopArgs) == 0 {
		return false
	}
	stopExe := binaryPath
	if sb := strings.TrimSpace(mf.StopBinary); sb != "" {
		if strings.ContainsAny(sb, `:/\`) || sb == "." || sb == ".." || filepath.IsAbs(sb) {
			m.log(mf.ID, "warn", fmt.Sprintf("ignoring unsafe stopBinary %q for %s", sb, mf.Name))
			return false
		}
		cand := filepath.Join(filepath.Dir(binaryPath), sb)
		if info, err := os.Stat(cand); err == nil && info.Mode().IsRegular() {
			stopExe = cand
		} else {
			return false
		}
	}
	vars := m.templateVars(mf, port, bindAddr)
	args, err := RenderArgs(mf.StopArgs, vars)
	if err != nil {
		m.log(mf.ID, "warn", fmt.Sprintf("stopArgs render failed for %s: %v", mf.Name, err))
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stopCmd := exec.CommandContext(ctx, stopExe, args...)
	winproc.ConfigureHiddenWindow(stopCmd)
	stopCmd.Dir = filepath.Dir(stopExe)
	if err := stopCmd.Run(); err != nil {
		m.log(mf.ID, "warn", fmt.Sprintf("graceful stop command for %s failed (%v); falling back to terminate", mf.Name, err))
		return false
	}
	return true
}

func (m *Manager) stopAndDone(id string) (<-chan struct{}, error) {
	m.mu.Lock()
	m.stopGen[id]++
	m.restarts[id] = 0
	entry := m.procs[id]
	if entry == nil {
		m.mu.Unlock()
		return nil, nil
	}
	done := entry.done
	alreadyStopping := entry.stopping
	entry.stopping = true
	cmd := entry.cmd
	binary := entry.binary
	port := entry.port
	bindAddr := m.bindAddr
	var mf config.ServiceManifest
	for _, cur := range m.manifests {
		if cur.ID == id {
			mf = cur
			break
		}
	}
	m.mu.Unlock()

	if alreadyStopping {
		return done, nil
	}

	timeout := m.stopTimeoutFor(mf)
	gracefulSent := false
	if cmd != nil && cmd.Process != nil {
		gracefulSent = m.runGracefulStop(mf, binary, port, bindAddr, timeout)
		if !gracefulSent {
			gracefulSent = winproc.SendGracefulStop(cmd)
		}
	}
	if gracefulSent {
		select {
		case <-done:
			m.invalidateStatusCache()
			return done, nil
		case <-time.After(timeout):
			m.log(id, "warn", fmt.Sprintf("%s did not exit within %s after graceful stop; terminating", id, timeout))
		}
	}

	m.mu.Lock()
	var (
		job *winproc.JobObject
		pid int
	)
	if m.procs[id] == entry {
		delete(m.procs, id)
	}
	job = entry.job
	entry.job = nil
	cmd = entry.cmd
	entry.cmd = nil
	if cmd != nil && cmd.Process != nil {
		pid = cmd.Process.Pid
	}
	m.mu.Unlock()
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

// StartAll starts all auto-start services in topological dependsOn order.
func (m *Manager) StartAll() []ServiceStatus {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	m.mu.RUnlock()

	ordered, err := topologicalOrder(manifests)
	if err != nil {
		m.log("services", "warn", fmt.Sprintf("%v; using manifest order", err))
	}
	for _, mf := range ordered {
		if !shouldAutoStart(mf) {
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

// StopAll stops all running services in reverse dependency order, then stops watchers.
func (m *Manager) StopAll() {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	running := make(map[string]bool, len(m.procs))
	for id := range m.procs {
		running[id] = true
	}
	wIDs := make([]string, 0, len(m.watchers))
	for id := range m.watchers {
		wIDs = append(wIDs, id)
	}
	m.mu.RUnlock()

	ordered, _ := topologicalOrder(manifests)
	handled := make(map[string]bool, len(running))
	for i := len(ordered) - 1; i >= 0; i-- {
		id := ordered[i].ID
		if running[id] {
			handled[id] = true
			_ = m.Stop(id)
		}
	}
	for id := range running {
		if !handled[id] {
			_ = m.Stop(id)
		}
	}
	for _, id := range wIDs {
		_ = m.StopWatcher(id)
	}
	m.StopAllPHPPools()
}

// Close shuts down every managed daemon, cancels pending restarts, releases Job Objects, and waits.
func (m *Manager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopCh)
	for id := range m.stopGen {
		m.stopGen[id]++
	}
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
