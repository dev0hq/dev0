package services

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

// PHPPoolSpec defines a concurrent per-version PHP-CGI FastCGI pool candidate.
type PHPPoolSpec struct {
	Version   string `json:"version"`
	CGIExe    string `json:"cgiExe"`
	Port      int    `json:"port"`
	SiteCount int    `json:"siteCount"`
}

// PHPPoolStatus reports the live state of a concurrent per-version PHP-CGI pool.
type PHPPoolStatus struct {
	Version      string  `json:"version"`
	Port         int     `json:"port"`
	BinaryPath   string  `json:"binaryPath"`
	Status       string  `json:"status"` // running, stopped, conflict, missing, error
	PID          int     `json:"pid"`
	MemoryMB     float64 `json:"memoryMb,omitempty"`
	CPUPercent   float64 `json:"cpuPercent,omitempty"`
	ProcessCount int     `json:"processCount,omitempty"`
	LastError    string  `json:"lastError,omitempty"`
	SiteCount    int     `json:"siteCount"`
}

func normalizePHPVersionKey(ver string) string {
	return strings.ToLower(strings.TrimSpace(ver))
}

func phpPoolGenKey(key string) string {
	return "php-pool:" + key
}

func setEnvVar(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	replaced := false
	for _, kv := range base {
		k, _, ok := strings.Cut(kv, "=")
		match := ok && (k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)))
		if match {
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

func safePHPPoolLogName(ver string) string {
	r := strings.NewReplacer(":", "-", "/", "-", "\\", "-", " ", "_", "..", "_")
	return "php-pool-" + r.Replace(ver) + ".log"
}

// StartPHPPool starts a dedicated loopback-bound PHP-CGI FastCGI pool for version inside its own Job Object.
func (m *Manager) StartPHPPool(version, cgiExe string, port int) (PHPPoolStatus, error) {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return PHPPoolStatus{}, fmt.Errorf("PHP pool version cannot be empty")
	}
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
	return m.startPHPPoolWithGen(version, cgiExe, port, gen, true)
}

func (m *Manager) startPHPPoolWithGen(version, cgiExe string, port int, gen uint64, manual bool) (PHPPoolStatus, error) {
	key := normalizePHPVersionKey(version)
	if key == "" {
		return PHPPoolStatus{}, fmt.Errorf("PHP pool version cannot be empty")
	}
	genKey := phpPoolGenKey(key)
	if port < 1024 || port > 65535 {
		return PHPPoolStatus{}, fmt.Errorf("PHP pool port %d must be between 1024 and 65535", port)
	}
	rawExe := strings.TrimSpace(cgiExe)
	if rawExe == "" {
		return PHPPoolStatus{}, fmt.Errorf("PHP %s cgi executable path is empty", version)
	}
	if isUNCOrDevicePath(rawExe) {
		return PHPPoolStatus{}, fmt.Errorf("UNC or device paths are not allowed: %q", cgiExe)
	}
	cleanExe := filepath.Clean(rawExe)
	if isUNCOrDevicePath(cleanExe) {
		return PHPPoolStatus{}, fmt.Errorf("UNC or device paths are not allowed: %q", cgiExe)
	}
	info, err := os.Stat(cleanExe)
	if err != nil {
		return PHPPoolStatus{}, fmt.Errorf("PHP %s cgi executable not accessible: %w", version, err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return PHPPoolStatus{}, fmt.Errorf("PHP %s cgi executable must be a regular file: %q", version, cgiExe)
	}

	st := PHPPoolStatus{
		Version:    strings.TrimSpace(version),
		Port:       port,
		BinaryPath: cleanExe,
	}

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
		if existing.starting {
			st.Status = "running"
			st.Port = existing.port
			st.BinaryPath = existing.binary
			m.mu.Unlock()
			return st, fmt.Errorf("PHP pool %s is already starting", version)
		}
		if existing.cmd != nil && existing.cmd.Process != nil {
			st.Status = "running"
			st.PID = existing.cmd.Process.Pid
			st.Port = existing.port
			st.BinaryPath = existing.binary
			m.mu.Unlock()
			return st, nil
		}
	}
	// Reject port collisions with other active PHP pools.
	for otherVer, other := range m.phpPools {
		if otherVer != key && other != nil && other.port == port {
			m.mu.Unlock()
			err := fmt.Errorf("port %d is already assigned to PHP pool %s", port, otherVer)
			st.Status = "conflict"
			st.LastError = err.Error()
			return st, err
		}
	}
	bindAddr := m.bindAddr
	maxBytes, keep := m.logRotateSettingsLocked()
	entry := &procEntry{
		starting: true,
		done:     make(chan struct{}),
		port:     port,
		binary:   cleanExe,
		source:   "php-pool",
		gen:      gen,
	}
	m.phpPools[key] = entry
	fallbackJob := m.job
	m.mu.Unlock()

	fail := func(status string, err error) (PHPPoolStatus, error) {
		m.mu.Lock()
		if m.phpPools[key] == entry {
			delete(m.phpPools, key)
		}
		if m.poolErrs == nil {
			m.poolErrs = make(map[string]string)
		}
		m.poolErrs[key] = err.Error()
		m.mu.Unlock()
		close(entry.done)
		st.Status = status
		st.LastError = err.Error()
		return st, err
	}

	if IsPortOpen(bindAddr, port, 150*time.Millisecond) {
		err := fmt.Errorf("port %d already occupied on %s", port, bindAddr)
		m.log("php:"+key, "warn", err.Error())
		return fail("conflict", err)
	}

	listenAddr := net.JoinHostPort(bindAddr, strconv.Itoa(port))
	cmd := exec.Command(cleanExe, "-b", listenAddr)
	winproc.ConfigureHiddenProcessGroup(cmd)
	cmd.Dir = filepath.Dir(cleanExe)
	cmd.Env = phpPoolEnv(os.Environ())

	var lf *os.File
	logPath := filepath.Join(m.paths.LogsDir, safePHPPoolLogName(key))
	if f, err := openServiceLogWithRotation(logPath, maxBytes, keep); err == nil {
		lf = f
		cmd.Stdout = lf
		cmd.Stderr = lf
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

	startErr := cmd.Start()
	if lf != nil {
		_ = lf.Close()
		lf = nil
	}
	if startErr != nil {
		if poolJob != nil {
			_ = poolJob.Close()
		}
		m.log("php:"+key, "err", fmt.Sprintf("failed to start PHP pool %s: %v", version, startErr))
		return fail("error", startErr)
	}

	assignJob := poolJob
	if assignJob == nil {
		assignJob = fallbackJob
	}
	if err := assignJob.Assign(cmd); err != nil {
		m.log("php:"+key, "warn", fmt.Sprintf("job assign warning for PHP %s: %v", version, err))
	}

	startedAt := time.Now()
	pid := cmd.Process.Pid
	m.mu.Lock()
	if m.closed || m.phpPools[key] != entry {
		m.mu.Unlock()
		if poolJob != nil {
			_ = poolJob.Close()
		} else {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		close(entry.done)
		st.Status = "stopped"
		return st, fmt.Errorf("PHP pool %s start cancelled", version)
	}
	entry.starting = false
	entry.cmd = cmd
	entry.job = poolJob
	entry.startedAt = startedAt
	if m.poolErrs != nil {
		delete(m.poolErrs, key)
	}
	m.wg.Add(1)
	m.mu.Unlock()

	m.log("php:"+key, "ok", fmt.Sprintf("started PHP %s pool (PID %d) on %s", version, pid, listenAddr))

	go func() {
		defer m.wg.Done()
		defer close(entry.done)
		waitErr := cmd.Wait()
		ranFor := time.Since(startedAt)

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
		job = entry.job
		entry.job = nil
		wasStopping = entry.stopping
		isClosed = m.closed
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
				if _, err := m.startPHPPoolWithGen(version, cleanExe, port, restartGen, false); err != nil {
					m.log("php:"+key, "err", fmt.Sprintf("auto-restart failed for PHP %s pool: %v", version, err))
					return
				}
				m.notifyState("php:"+key, "restarted", fmt.Sprintf("PHP %s pool auto-restarted (attempt %d/%d)", version, attempt, maxAutoRestarts))
			}()
		}
	}()

	st.Status = "running"
	st.PID = pid
	return st, nil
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
	job := entry.job
	entry.job = nil
	cmd := entry.cmd
	entry.cmd = nil
	delete(m.phpPools, key)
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

	for _, sp := range specs {
		key := normalizePHPVersionKey(sp.Version)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		st := PHPPoolStatus{
			Version:    sp.Version,
			Port:       sp.Port,
			BinaryPath: sp.CGIExe,
			SiteCount:  sp.SiteCount,
			LastError:  m.poolErrs[key],
		}
		if entry := m.phpPools[key]; entry != nil {
			st.Status = "running"
			st.Port = entry.port
			st.BinaryPath = entry.binary
			if entry.cmd != nil && entry.cmd.Process != nil {
				st.PID = entry.cmd.Process.Pid
				if entry.job != nil {
					toSample = append(toSample, sampleTarget{idx: len(out), entry: entry, job: entry.job})
				}
			}
		} else if sp.CGIExe == "" {
			st.Status = "missing"
		} else if st.LastError != "" {
			st.Status = "error"
		} else {
			st.Status = "stopped"
		}
		out = append(out, st)
	}
	// Include any manually started pools not present in specs.
	for key, entry := range m.phpPools {
		if seen[key] || entry == nil {
			continue
		}
		st := PHPPoolStatus{
			Version:    key,
			Port:       entry.port,
			BinaryPath: entry.binary,
			Status:     "running",
		}
		if entry.cmd != nil && entry.cmd.Process != nil {
			st.PID = entry.cmd.Process.Pid
			if entry.job != nil {
				toSample = append(toSample, sampleTarget{idx: len(out), entry: entry, job: entry.job})
			}
		}
		out = append(out, st)
	}
	m.mu.RUnlock()

	now := time.Now()
	for _, tgt := range toSample {
		memMB, cpuPct, procs, _ := tgt.entry.telemetry.sample(tgt.job, now)
		out[tgt.idx].MemoryMB = memMB
		out[tgt.idx].CPUPercent = cpuPct
		out[tgt.idx].ProcessCount = procs
	}
	for i := range out {
		if out[i].Status == "stopped" && out[i].Port > 0 && IsPortOpen(bindAddr, out[i].Port, 80*time.Millisecond) {
			out[i].Status = "conflict"
			if out[i].LastError == "" {
				out[i].LastError = fmt.Sprintf("Port %d is already in use on %s", out[i].Port, bindAddr)
			}
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].Version < out[j].Version
	})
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
		if _, err := m.StartPHPPool(sp.Version, sp.CGIExe, sp.Port); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return m.ListPHPPools(specs), firstErr
}
