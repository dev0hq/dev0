package services

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// MinPHPPoolWorkers is the minimum worker count for a PHP FastCGI pool.
	MinPHPPoolWorkers = 1
	// MaxPHPPoolWorkers is the maximum bounded worker count for a PHP FastCGI pool.
	MaxPHPPoolWorkers = 4
)

// ClampPHPPoolWorkers clamps a requested PHP pool worker count to [1, 4].
func ClampPHPPoolWorkers(workers int) int {
	return min(MaxPHPPoolWorkers, max(MinPHPPoolWorkers, workers))
}

type phpPoolRuntime struct {
	workers     int
	workerPorts []int
	extraCmds   []*exec.Cmd
	lbListener  net.Listener
}

var (
	phpPoolMetaMu      sync.Mutex
	phpPoolRuntimes    = make(map[*Manager]map[string]*phpPoolRuntime)
	phpPoolWorkerPrefs = make(map[*Manager]map[string]int)
)

// PHPPoolSpec defines a concurrent per-version PHP-CGI FastCGI pool candidate.
type PHPPoolSpec struct {
	Version   string `json:"version"`
	CGIExe    string `json:"cgiExe"`
	Port      int    `json:"port"`
	SiteCount int    `json:"siteCount"`
	Workers   int    `json:"workers,omitempty"`
}

// PHPPoolStatus reports the live state of a concurrent per-version PHP-CGI pool.
type PHPPoolStatus struct {
	Version      string  `json:"version"`
	Port         int     `json:"port"`
	BinaryPath   string  `json:"binaryPath"`
	Status       string  `json:"status"` // running, stopped, conflict, missing, error
	PID          int     `json:"pid"`
	Workers      int     `json:"workers,omitempty"`
	WorkerPorts  []int   `json:"workerPorts,omitempty"`
	MemoryMB     float64 `json:"memoryMb,omitempty"`
	CPUPercent   float64 `json:"cpuPercent,omitempty"`
	ProcessCount int     `json:"processCount,omitempty"`
	LastError    string  `json:"lastError,omitempty"`
	SiteCount    int     `json:"siteCount"`
}

func normalizePHPVersionKey(ver string) string { return strings.ToLower(strings.TrimSpace(ver)) }
func phpPoolGenKey(key string) string          { return "php-pool:" + key }

func setEnvVar(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		if ok && (k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key))) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

func phpPoolEnv(base []string) []string {
	return setEnvVar(base, "PHP_FCGI_MAX_REQUESTS", "0")
}

func phpPoolEnvWithWorkers(base []string, workers int) []string {
	return setEnvVar(phpPoolEnv(base), "PHP_FCGI_CHILDREN", strconv.Itoa(ClampPHPPoolWorkers(workers)))
}

// SetPHPPoolWorkers records the desired worker count (clamped to 1..4) for version.
func (m *Manager) SetPHPPoolWorkers(version string, workers int) int {
	clamped := ClampPHPPoolWorkers(workers)
	if key := normalizePHPVersionKey(version); key != "" {
		phpPoolMetaMu.Lock()
		if phpPoolWorkerPrefs[m] == nil {
			phpPoolWorkerPrefs[m] = make(map[string]int)
		}
		phpPoolWorkerPrefs[m][key] = clamped
		phpPoolMetaMu.Unlock()
	}
	return clamped
}

// GetPHPPoolWorkers returns the configured worker count (1..4) for version.
func (m *Manager) GetPHPPoolWorkers(version string) int {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return MinPHPPoolWorkers
	}
	phpPoolMetaMu.Lock()
	n := phpPoolWorkerPrefs[m][key]
	phpPoolMetaMu.Unlock()
	return ClampPHPPoolWorkers(n)
}

func (m *Manager) setPoolRuntime(key string, rt *phpPoolRuntime) {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	if rt == nil {
		if sub := phpPoolRuntimes[m]; sub != nil {
			delete(sub, key)
			if len(sub) == 0 {
				delete(phpPoolRuntimes, m)
			}
		}
		return
	}
	if phpPoolRuntimes[m] == nil {
		phpPoolRuntimes[m] = make(map[string]*phpPoolRuntime)
	}
	phpPoolRuntimes[m][key] = rt
}

func (m *Manager) getPoolRuntime(key string) *phpPoolRuntime {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	return phpPoolRuntimes[m][key]
}

func (m *Manager) popPoolRuntime(key string) *phpPoolRuntime {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	sub := phpPoolRuntimes[m]
	if sub == nil {
		return nil
	}
	rt := sub[key]
	delete(sub, key)
	if len(sub) == 0 {
		delete(phpPoolRuntimes, m)
	}
	return rt
}

func (m *Manager) reservedWorkerPorts(excludeKey string) map[int]bool {
	phpPoolMetaMu.Lock()
	defer phpPoolMetaMu.Unlock()
	used := make(map[int]bool)
	for k, rt := range phpPoolRuntimes[m] {
		if k == excludeKey || rt == nil {
			continue
		}
		for _, p := range rt.workerPorts {
			used[p] = true
		}
	}
	return used
}

func allocatePoolWorkerPorts(bindAddr string, count int, reserved map[int]bool) ([]int, error) {
	lns := make([]net.Listener, 0, count)
	ports := make([]int, 0, count)
	defer func() {
		for _, ln := range lns {
			_ = ln.Close()
		}
	}()
	for len(ports) < count {
		ln, err := net.Listen("tcp", net.JoinHostPort(bindAddr, "0"))
		if err != nil {
			return nil, fmt.Errorf("allocate worker port: %w", err)
		}
		lns = append(lns, ln)
		if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok && tcpAddr.Port >= 1024 && !reserved[tcpAddr.Port] {
			reserved[tcpAddr.Port] = true
			ports = append(ports, tcpAddr.Port)
		}
	}
	return ports, nil
}

func servePoolRoundRobin(ln net.Listener, bindAddr string, workerPorts []int) {
	var rr atomic.Uint64
	for {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		go forwardPoolConn(client, bindAddr, workerPorts, int((rr.Add(1)-1)%uint64(len(workerPorts))))
	}
}

func forwardPoolConn(client net.Conn, bindAddr string, workerPorts []int, startIdx int) {
	defer func() { _ = client.Close() }()
	var backend net.Conn
	for i := 0; i < len(workerPorts); i++ {
		addr := net.JoinHostPort(bindAddr, strconv.Itoa(workerPorts[(startIdx+i)%len(workerPorts)]))
		if conn, err := net.DialTimeout("tcp", addr, 2*time.Second); err == nil {
			backend = conn
			break
		}
	}
	if backend == nil {
		return
	}
	defer func() { _ = backend.Close() }()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(backend, client)
		if tc, ok := backend.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
		close(done)
	}()
	_, _ = io.Copy(client, backend)
	if tc, ok := client.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	<-done
}

func safePHPPoolLogName(ver string) string {
	r := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_", "..", "_")
	return "php-pool-" + r.Replace(ver) + ".log"
}

func validatePHPPoolArgs(version, cgiExe string, port int) (key, cleanExe string, err error) {
	key = normalizePHPVersionKey(version)
	if key == "" {
		return "", "", fmt.Errorf("PHP pool version cannot be empty")
	}
	if port < 1024 || port > 65535 {
		return "", "", fmt.Errorf("PHP pool port %d must be between 1024 and 65535", port)
	}
	rawExe := strings.TrimSpace(cgiExe)
	if rawExe == "" {
		return "", "", fmt.Errorf("PHP %s cgi executable path is empty", version)
	}
	cleanExe = filepath.Clean(rawExe)
	if isUNCOrDevicePath(rawExe) || isUNCOrDevicePath(cleanExe) {
		return "", "", fmt.Errorf("UNC or device paths are not allowed: %q", cgiExe)
	}
	info, statErr := os.Stat(cleanExe)
	if statErr != nil {
		return "", "", fmt.Errorf("PHP %s cgi executable not accessible: %w", version, statErr)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", "", fmt.Errorf("PHP %s cgi executable must be a regular file: %q", version, cgiExe)
	}
	return key, cleanExe, nil
}

func cleanupPoolProcs(lbLn net.Listener, job *winproc.JobObject, cmds []*exec.Cmd, wait bool) {
	if lbLn != nil {
		_ = lbLn.Close()
	}
	if job != nil {
		_ = job.Close()
	}
	for _, c := range cmds {
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
		if wait && c != nil {
			_ = c.Wait()
		}
	}
}

func waitPoolCmds(cmds []*exec.Cmd) error {
	if len(cmds) == 1 {
		return cmds[0].Wait()
	}
	errCh := make(chan error, len(cmds))
	for _, c := range cmds {
		go func(proc *exec.Cmd) { errCh <- proc.Wait() }(c)
	}
	var firstErr error
	for range cmds {
		if e := <-errCh; e != nil && firstErr == nil {
			firstErr = e
		}
	}
	return firstErr
}

// StartPHPPool starts a dedicated loopback-bound PHP-CGI FastCGI pool for version inside its own Job Object.
func (m *Manager) StartPHPPool(version, cgiExe string, port int) (PHPPoolStatus, error) {
	return m.StartPHPPoolWithWorkers(version, cgiExe, port, m.GetPHPPoolWorkers(version))
}

// StartPHPPoolWithWorkers starts a loopback-bound PHP-CGI FastCGI pool with 1..4 workers.
// For 1 worker it binds php-cgi directly on port; for 2..4 workers it spawns bounded workers
// on conflict-free loopback ports behind a loopback round-robin TCP balancer on port.
func (m *Manager) StartPHPPoolWithWorkers(version, cgiExe string, port, workers int) (PHPPoolStatus, error) {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return PHPPoolStatus{}, fmt.Errorf("PHP pool version cannot be empty")
	}
	clamped := m.SetPHPPoolWorkers(version, workers)
	genKey := phpPoolGenKey(key)
	m.mu.Lock()
	if m.stopGen == nil {
		m.stopGen = make(map[string]uint64)
	}
	if m.restarts == nil {
		m.restarts = make(map[string]int)
	}
	m.stopGen[genKey]++
	gen := m.stopGen[genKey]
	m.restarts[genKey] = 0
	m.mu.Unlock()
	return m.startPHPPoolWithGen(version, cgiExe, port, clamped, gen, true)
}

func (m *Manager) startPHPPoolWithGen(version, cgiExe string, port, workers int, gen uint64, manual bool) (PHPPoolStatus, error) {
	key, cleanExe, err := validatePHPPoolArgs(version, cgiExe, port)
	if err != nil {
		return PHPPoolStatus{}, err
	}
	workers = ClampPHPPoolWorkers(workers)
	genKey := phpPoolGenKey(key)
	st := PHPPoolStatus{Version: strings.TrimSpace(version), Port: port, BinaryPath: cleanExe, Workers: workers}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return st, fmt.Errorf("service manager is closed")
	}
	if !manual && m.stopGen[genKey] != gen {
		m.mu.Unlock()
		st.Status = "stopped"
		return st, nil
	}
	if m.phpPools == nil {
		m.phpPools = make(map[string]*procEntry)
	}
	if existing := m.phpPools[key]; existing != nil {
		st.Status, st.Port, st.BinaryPath = "running", existing.port, existing.binary
		if existing.starting {
			m.mu.Unlock()
			return st, fmt.Errorf("PHP pool %s is already starting", version)
		}
		if existing.cmd != nil && existing.cmd.Process != nil {
			st.PID = existing.cmd.Process.Pid
			m.mu.Unlock()
			if rt := m.getPoolRuntime(key); rt != nil {
				st.Workers, st.WorkerPorts = rt.workers, append([]int(nil), rt.workerPorts...)
			}
			return st, nil
		}
	}
	reserved := m.reservedWorkerPorts(key)
	for otherVer, other := range m.phpPools {
		if otherVer != key && other != nil {
			reserved[other.port] = true
			if other.port == port {
				m.mu.Unlock()
				err := fmt.Errorf("port %d is already assigned to PHP pool %s", port, otherVer)
				st.Status, st.LastError = "conflict", err.Error()
				return st, err
			}
		}
	}
	if reserved[port] {
		m.mu.Unlock()
		err := fmt.Errorf("port %d is already in use by another PHP pool worker", port)
		st.Status, st.LastError = "conflict", err.Error()
		return st, err
	}
	reserved[port] = true
	bindAddr := m.bindAddr
	maxBytes, keep := m.logRotateSettingsLocked()
	entry := &procEntry{starting: true, done: make(chan struct{}), port: port, binary: cleanExe, source: "php-pool", gen: gen}
	m.phpPools[key] = entry
	fallbackJob := m.job
	m.mu.Unlock()

	fail := func(status string, failErr error) (PHPPoolStatus, error) {
		m.mu.Lock()
		if m.phpPools[key] == entry {
			delete(m.phpPools, key)
		}
		if m.poolErrs == nil {
			m.poolErrs = make(map[string]string)
		}
		m.poolErrs[key] = failErr.Error()
		m.mu.Unlock()
		close(entry.done)
		st.Status, st.LastError = status, failErr.Error()
		return st, failErr
	}

	if IsPortOpen(bindAddr, port, 150*time.Millisecond) {
		err := fmt.Errorf("port %d already occupied on %s", port, bindAddr)
		m.log("php:"+key, "warn", err.Error())
		return fail("conflict", err)
	}

	listenAddr := net.JoinHostPort(bindAddr, strconv.Itoa(port))
	var lbLn net.Listener
	workerPorts := []int{port}
	if workers > 1 {
		ln, lerr := net.Listen("tcp", listenAddr)
		if lerr != nil {
			m.log("php:"+key, "warn", fmt.Sprintf("bind multi-worker PHP %s listener %s: %v", version, listenAddr, lerr))
			return fail("conflict", fmt.Errorf("port %d already occupied on %s: %w", port, bindAddr, lerr))
		}
		wPorts, perr := allocatePoolWorkerPorts(bindAddr, workers, reserved)
		if perr != nil {
			_ = ln.Close()
			return fail("error", perr)
		}
		lbLn, workerPorts = ln, wPorts
	}

	var lf *os.File
	if f, lerr := openServiceLogWithRotation(filepath.Join(m.paths.LogsDir, safePHPPoolLogName(key)), maxBytes, keep); lerr == nil {
		lf = f
	}
	defer func() {
		if lf != nil {
			_ = lf.Close()
		}
	}()

	poolJob, jobErr := winproc.NewJobObject()
	if jobErr != nil {
		m.log("php:"+key, "warn", fmt.Sprintf("per-pool job unavailable for PHP %s, using shared job: %v", version, jobErr))
	}
	assignJob := poolJob
	if assignJob == nil {
		assignJob = fallbackJob
	}
	workerEnv := phpPoolEnv(os.Environ())
	if workers > 1 {
		workerEnv = phpPoolEnvWithWorkers(workerEnv, 1)
	}

	cmds := make([]*exec.Cmd, 0, len(workerPorts))
	for _, wp := range workerPorts {
		c := exec.Command(cleanExe, "-b", net.JoinHostPort(bindAddr, strconv.Itoa(wp)))
		winproc.ConfigureHiddenProcessGroup(c)
		c.Dir = filepath.Dir(cleanExe)
		c.Env = workerEnv
		if lf != nil {
			c.Stdout, c.Stderr = lf, lf
		}
		if startErr := c.Start(); startErr != nil {
			cleanupPoolProcs(lbLn, poolJob, cmds, true)
			m.log("php:"+key, "err", fmt.Sprintf("failed to start PHP pool %s: %v", version, startErr))
			return fail("error", startErr)
		}
		if err := assignJob.Assign(c); err != nil {
			m.log("php:"+key, "warn", fmt.Sprintf("job assign warning for PHP %s: %v", version, err))
		}
		cmds = append(cmds, c)
	}
	if lf != nil {
		_ = lf.Close()
		lf = nil
	}

	startedAt := time.Now()
	pid := cmds[0].Process.Pid
	m.mu.Lock()
	if m.closed || m.phpPools[key] != entry {
		m.mu.Unlock()
		cleanupPoolProcs(lbLn, poolJob, cmds, true)
		close(entry.done)
		st.Status = "stopped"
		return st, fmt.Errorf("PHP pool %s start cancelled", version)
	}
	entry.starting, entry.cmd, entry.job, entry.startedAt = false, cmds[0], poolJob, startedAt
	if m.poolErrs != nil {
		delete(m.poolErrs, key)
	}
	m.wg.Add(1)
	m.mu.Unlock()

	rt := &phpPoolRuntime{
		workers:     workers,
		workerPorts: append([]int(nil), workerPorts...),
		extraCmds:   cmds[1:],
		lbListener:  lbLn,
	}
	m.setPoolRuntime(key, rt)
	if lbLn != nil {
		go servePoolRoundRobin(lbLn, bindAddr, rt.workerPorts)
	}

	m.log("php:"+key, "ok", fmt.Sprintf("started PHP %s pool (%d worker(s), PID %d) on %s", version, workers, pid, listenAddr))
	go m.supervisePHPPool(key, version, cleanExe, port, workers, entry, cmds, startedAt)

	st.Status, st.PID, st.Workers, st.WorkerPorts = "running", pid, workers, append([]int(nil), workerPorts...)
	return st, nil
}

func (m *Manager) supervisePHPPool(key, version, cleanExe string, port, workers int, entry *procEntry, cmds []*exec.Cmd, startedAt time.Time) {
	defer m.wg.Done()
	defer close(entry.done)
	waitErr := waitPoolCmds(cmds)
	ranFor := time.Since(startedAt)
	genKey := phpPoolGenKey(key)

	var (
		job           *winproc.JobObject
		wasStopping   bool
		isClosed      bool
		shouldRestart bool
		exhausted     bool
		attempt       int
		backoff       time.Duration
	)
	m.mu.Lock()
	job, entry.job = entry.job, nil
	wasStopping, isClosed = entry.stopping, m.closed
	if m.phpPools[key] == entry {
		delete(m.phpPools, key)
		if waitErr != nil && !wasStopping {
			if m.poolErrs == nil {
				m.poolErrs = make(map[string]string)
			}
			m.poolErrs[key] = waitErr.Error()
		}
	}
	if !isClosed && !wasStopping && m.stopGen[genKey] == entry.gen {
		if ranFor >= stableRunResetAfter {
			m.restarts[genKey] = 0
		}
		if m.restarts[genKey] < maxAutoRestarts {
			m.restarts[genKey]++
			attempt = m.restarts[genKey]
			backoff = min(30*time.Second, restartBackoffBase*time.Duration(1<<uint(attempt-1)))
			shouldRestart = true
			m.wg.Add(1)
		} else {
			exhausted = true
			if m.poolErrs == nil {
				m.poolErrs = make(map[string]string)
			}
			if m.poolErrs[key] == "" {
				m.poolErrs[key] = fmt.Sprintf("PHP %s pool stopped after %d restart attempts", version, maxAutoRestarts)
			}
		}
	}
	m.mu.Unlock()
	if popped := m.popPoolRuntime(key); popped != nil && popped.lbListener != nil {
		_ = popped.lbListener.Close()
	}
	if job != nil {
		_ = job.Close()
	}
	if waitErr != nil && !wasStopping {
		m.log("php:"+key, "warn", fmt.Sprintf("PHP %s pool exited unexpectedly: %v", version, waitErr))
		if !isClosed {
			m.notifyState("php:"+key, "crashed", fmt.Sprintf("PHP %s pool exited unexpectedly: %v", version, waitErr))
		}
	} else if !wasStopping && !isClosed {
		m.log("php:"+key, "warn", fmt.Sprintf("PHP %s pool exited unexpectedly", version))
		m.notifyState("php:"+key, "crashed", fmt.Sprintf("PHP %s pool exited unexpectedly", version))
	} else {
		m.log("php:"+key, "info", fmt.Sprintf("stopped PHP %s pool", version))
	}
	if exhausted {
		m.log("php:"+key, "err", fmt.Sprintf("PHP %s pool reached max auto-restarts (%d); giving up", version, maxAutoRestarts))
		m.notifyState("php:"+key, "restart-exhausted", fmt.Sprintf("PHP %s pool stopped after %d restart attempts", version, maxAutoRestarts))
	}
	if shouldRestart {
		m.log("php:"+key, "info", fmt.Sprintf("scheduling auto-restart for PHP %s pool (attempt %d/%d in %s)", version, attempt, maxAutoRestarts, backoff))
		restartGen := entry.gen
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
			cancelled := m.closed || m.stopGen[genKey] != restartGen
			m.mu.RUnlock()
			if cancelled {
				return
			}
			if _, err := m.startPHPPoolWithGen(version, cleanExe, port, workers, restartGen, false); err != nil {
				m.log("php:"+key, "err", fmt.Sprintf("auto-restart failed for PHP %s pool: %v", version, err))
				return
			}
			m.notifyState("php:"+key, "restarted", fmt.Sprintf("PHP %s pool auto-restarted (attempt %d/%d)", version, attempt, maxAutoRestarts))
		}()
	}
}

// StopPHPPool terminates a running concurrent PHP-CGI pool for version.
func (m *Manager) StopPHPPool(version string) error {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return nil
	}
	genKey := phpPoolGenKey(key)
	m.mu.Lock()
	if m.stopGen == nil {
		m.stopGen = make(map[string]uint64)
	}
	m.stopGen[genKey]++
	if m.restarts != nil {
		m.restarts[genKey] = 0
	}
	if m.poolErrs != nil {
		delete(m.poolErrs, key)
	}
	entry := m.phpPools[key]
	if entry == nil {
		m.mu.Unlock()
		return nil
	}
	entry.stopping = true
	job, cmd := entry.job, entry.cmd
	entry.job, entry.cmd = nil, nil
	delete(m.phpPools, key)
	m.mu.Unlock()

	rt := m.popPoolRuntime(key)
	var err error
	if rt != nil && rt.lbListener != nil {
		_ = rt.lbListener.Close()
	}
	if job != nil {
		err = job.Close()
	}
	if cmd != nil && cmd.Process != nil && (job == nil || err != nil) {
		if killErr := cmd.Process.Kill(); err == nil {
			err = killErr
		}
	}
	if rt != nil && (job == nil || err != nil) {
		for _, extra := range rt.extraCmds {
			if extra != nil && extra.Process != nil {
				_ = extra.Process.Kill()
			}
		}
	}
	return err
}

// StopAllPHPPools stops all running concurrent PHP-CGI pools.
func (m *Manager) StopAllPHPPools() {
	m.mu.RLock()
	keys := make([]string, 0, len(m.phpPools))
	for k := range m.phpPools {
		keys = append(keys, k)
	}
	m.mu.RUnlock()
	for _, k := range keys {
		_ = m.StopPHPPool(k)
	}
	phpPoolMetaMu.Lock()
	delete(phpPoolRuntimes, m)
	delete(phpPoolWorkerPrefs, m)
	phpPoolMetaMu.Unlock()
}

// ListPHPPools merges configured PHP pool specs with live running pool state and telemetry.
func (m *Manager) ListPHPPools(specs []PHPPoolSpec) []PHPPoolStatus {
	type sampleTarget struct {
		idx   int
		entry *procEntry
		job   *winproc.JobObject
	}
	m.mu.RLock()
	bindAddr := m.bindAddr
	seen := make(map[string]bool, len(specs))
	out := make([]PHPPoolStatus, 0, len(specs)+len(m.phpPools))
	var toSample []sampleTarget

	attachRunning := func(idx int, key string, entry *procEntry, st *PHPPoolStatus) {
		st.Status, st.Port, st.BinaryPath = "running", entry.port, entry.binary
		if rt := m.getPoolRuntime(key); rt != nil {
			st.Workers, st.WorkerPorts = rt.workers, append([]int(nil), rt.workerPorts...)
		}
		if entry.cmd != nil && entry.cmd.Process != nil {
			st.PID = entry.cmd.Process.Pid
			if entry.job != nil {
				toSample = append(toSample, sampleTarget{idx: idx, entry: entry, job: entry.job})
			}
		}
	}

	for _, sp := range specs {
		key := normalizePHPVersionKey(sp.Version)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		wantWorkers := sp.Workers
		if wantWorkers <= 0 {
			wantWorkers = m.GetPHPPoolWorkers(sp.Version)
		} else {
			wantWorkers = ClampPHPPoolWorkers(wantWorkers)
		}
		st := PHPPoolStatus{
			Version: sp.Version, Port: sp.Port, BinaryPath: sp.CGIExe,
			Workers: wantWorkers, SiteCount: sp.SiteCount, LastError: m.poolErrs[key],
		}
		if entry := m.phpPools[key]; entry != nil {
			attachRunning(len(out), key, entry, &st)
		} else if sp.CGIExe == "" {
			st.Status = "missing"
		} else if st.LastError != "" {
			st.Status = "error"
		} else {
			st.Status = "stopped"
		}
		out = append(out, st)
	}
	for key, entry := range m.phpPools {
		if seen[key] || entry == nil {
			continue
		}
		st := PHPPoolStatus{Version: key, Workers: m.GetPHPPoolWorkers(key)}
		attachRunning(len(out), key, entry, &st)
		out = append(out, st)
	}
	m.mu.RUnlock()

	now := time.Now()
	for _, tgt := range toSample {
		memMB, cpuPct, procs, _ := tgt.entry.telemetry.sample(tgt.job, now)
		out[tgt.idx].MemoryMB, out[tgt.idx].CPUPercent, out[tgt.idx].ProcessCount = memMB, cpuPct, procs
	}
	for i := range out {
		if out[i].Status == "running" && out[i].ProcessCount == 0 && out[i].Workers > 0 {
			out[i].ProcessCount = out[i].Workers
		}
		if out[i].Status == "stopped" && out[i].Port > 0 && IsPortOpen(bindAddr, out[i].Port, 80*time.Millisecond) {
			out[i].Status = "conflict"
			if out[i].LastError == "" {
				out[i].LastError = fmt.Sprintf("Port %d is already in use on %s", out[i].Port, bindAddr)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

// SyncPHPPools ensures pools for specs with SiteCount > 0 are started (when CGIExe exists),
// leaving unused pools stopped. Returns the resulting pool list and the first start error if any.
func (m *Manager) SyncPHPPools(specs []PHPPoolSpec) ([]PHPPoolStatus, error) {
	var firstErr error
	for _, sp := range specs {
		if sp.SiteCount <= 0 || strings.TrimSpace(sp.CGIExe) == "" || sp.Port < 1024 {
			continue
		}
		workers := sp.Workers
		if workers <= 0 {
			workers = m.GetPHPPoolWorkers(sp.Version)
		}
		if _, err := m.StartPHPPoolWithWorkers(sp.Version, sp.CGIExe, sp.Port, workers); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return m.ListPHPPools(specs), firstErr
}
