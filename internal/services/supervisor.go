package services

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/winproc"
)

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

	cmd := exec.CommandContext(context.Background(), st.BinaryPath, args...)
	winproc.ConfigureHiddenProcessGroup(cmd)
	cmd.Dir = filepath.Dir(st.BinaryPath)
	var vaultEnv map[string]string
	if len(mf.EnvFromVault) > 0 {
		m.mu.RLock()
		vaultFn := m.vaultEnvFn
		m.mu.RUnlock()
		if vaultFn != nil {
			vaultEnv = vaultFn(mf.ID, mf.EnvFromVault)
		}
	}
	if len(mf.Env) > 0 || len(vaultEnv) > 0 {
		cmd.Env = os.Environ()
		for k, v := range mf.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		for k, v := range vaultEnv {
			if strings.TrimSpace(k) != "" {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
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

	limits := winproc.JobLimits{
		MemoryLimitMB: mf.MemoryLimitMB,
		CPULimitPct:   mf.CPULimitPct,
	}
	svcJob, jobErr := winproc.NewJobObjectWithLimits(limits)
	if jobErr != nil && (limits.MemoryLimitMB > 0 || limits.CPULimitPct > 0) {
		svcJob, jobErr = winproc.NewJobObject()
	}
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
