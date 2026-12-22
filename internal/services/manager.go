package services

import (
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/downloader"
	"github.com/dev0hq/dev0/internal/winproc"
)

// ServiceStatus describes the live state of one managed service manifest.
type ServiceStatus struct {
	ID             string                      `json:"id"`
	Name           string                      `json:"name"`
	Category       string                      `json:"category"`
	Version        string                      `json:"version"`
	Source         string                      `json:"source"`
	BinaryPath     string                      `json:"binaryPath"`
	Ports          []int                       `json:"ports"`
	ActivePort     int                         `json:"activePort"`
	Status         string                      `json:"status"` // running, stopped, conflict, missing, error
	PID            int                         `json:"pid"`
	StartedAt      string                      `json:"startedAt,omitempty"`
	LastError      string                      `json:"lastError,omitempty"`
	BuiltIn        bool                        `json:"builtIn"`
	Enabled        bool                        `json:"enabled"`
	HealthProbe    string                      `json:"healthProbe,omitempty"`
	Healthy        *bool                       `json:"healthy,omitempty"`
	ProbeLatencyMs int64                       `json:"probeLatencyMs,omitempty"`
	DependsOn      []string                    `json:"dependsOn,omitempty"`
	RestartPolicy  string                      `json:"restartPolicy,omitempty"`
	AutoStart      *bool                       `json:"autoStart,omitempty"`
	DownloadURL    string                      `json:"downloadUrl,omitempty"`
	MemoryMB       float64                     `json:"memoryMb,omitempty"`
	CPUPercent     float64                     `json:"cpuPercent,omitempty"`
	ProcessCount   int                         `json:"processCount,omitempty"`
	MemoryHistory  []float64                   `json:"memoryHistory,omitempty"`
	Candidates     []downloader.DetectedBinary `json:"candidates"`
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
	vaultEnvFn     func(serviceID string, keys []string) map[string]string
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

// SetVaultEnvResolver registers a callback that resolves ServiceManifest v2 envFromVault keys
// from the OS keyring without exposing secret values to logs or config files.
func (m *Manager) SetVaultEnvResolver(fn func(serviceID string, keys []string) map[string]string) {
	m.mu.Lock()
	m.vaultEnvFn = fn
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

func (m *Manager) log(src, lvl, msg string) {
	if m.onLog != nil {
		m.onLog(src, lvl, msg)
	}
}

func (m *Manager) invalidateStatusCache() {
	m.statusGen.Add(1)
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
