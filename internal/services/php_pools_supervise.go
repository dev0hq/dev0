package services

import (
	"fmt"
	"os/exec"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

func (m *Manager) supervisePHPPool(key, version, cleanExe string, port, workers int, entry *procEntry, cmds []*exec.Cmd, workerPorts []int, bindAddr string, maxBytes int64, keep int, fallbackJob *winproc.JobObject, startedAt time.Time) {
	defer m.wg.Done()
	defer close(entry.done)
	genKey := phpPoolGenKey(key)

	if len(cmds) > 1 {
		m.superviseMultiWorkerPHPPool(key, version, cleanExe, entry, cmds, workerPorts, bindAddr, maxBytes, keep, fallbackJob, startedAt)
		return
	}

	waitErr := waitPoolCmds(cmds)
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

func (m *Manager) restartPoolWorkerWithBackoff(
	key, version, cleanExe string,
	entry *procEntry,
	idx, wPort int,
	bindAddr string,
	maxBytes int64,
	keep int,
	fallbackJob *winproc.JobObject,
	restarts *int,
) (*exec.Cmd, bool) {
	genKey := phpPoolGenKey(key)
	for {
		if *restarts >= maxAutoRestarts {
			m.log("php:"+key, "err", fmt.Sprintf("PHP %s pool worker %d reached max auto-restarts (%d)", version, idx, maxAutoRestarts))
			m.notifyState("php:"+key, "restart-exhausted", fmt.Sprintf("PHP %s pool worker %d stopped after %d restart attempts", version, idx, maxAutoRestarts))
			return nil, false
		}
		*restarts++
		attempt := *restarts
		backoff := min(30*time.Second, restartBackoffBase*time.Duration(1<<uint(attempt-1)))
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-m.stopCh:
			timer.Stop()
			return nil, false
		}
		m.mu.RLock()
		stopping := entry.stopping || m.closed || m.stopGen[genKey] != entry.gen
		assignJob := entry.job
		m.mu.RUnlock()
		if stopping {
			return nil, false
		}
		if assignJob == nil {
			assignJob = fallbackJob
		}
		newCmd, sErr := m.startPoolWorkerCompat(key, cleanExe, bindAddr, wPort, maxBytes, keep, assignJob)
		if sErr != nil {
			m.log("php:"+key, "err", fmt.Sprintf("failed to restart PHP %s pool worker %d (port %d, attempt %d/%d): %v", version, idx, wPort, attempt, maxAutoRestarts, sErr))
			continue
		}
		m.mu.RLock()
		stoppedAfterStart := entry.stopping || m.closed || m.stopGen[genKey] != entry.gen
		m.mu.RUnlock()
		if stoppedAfterStart {
			if newCmd.Process != nil {
				_ = newCmd.Process.Kill()
			}
			_ = newCmd.Wait()
			return nil, false
		}
		m.replacePoolWorkerCmd(key, idx, newCmd)
		if idx == 0 {
			m.mu.Lock()
			if m.phpPools[key] == entry {
				entry.cmd = newCmd
			}
			m.mu.Unlock()
		}
		m.log("php:"+key, "info", fmt.Sprintf("restarted PHP %s pool worker %d (port %d, attempt %d/%d)", version, idx, wPort, attempt, maxAutoRestarts))
		m.notifyState("php:"+key, "restarted", fmt.Sprintf("PHP %s pool worker %d auto-restarted (attempt %d/%d)", version, idx, attempt, maxAutoRestarts))
		return newCmd, true
	}
}

func (m *Manager) superviseMultiWorkerPHPPool(key, version, cleanExe string, entry *procEntry, cmds []*exec.Cmd, workerPorts []int, bindAddr string, maxBytes int64, keep int, fallbackJob *winproc.JobObject, startedAt time.Time) {
	genKey := phpPoolGenKey(key)
	var (
		errMu    sync.Mutex
		firstErr error
		wwg      sync.WaitGroup
	)
	for i := range cmds {
		idx := i
		cmd := cmds[i]
		wPort := workerPorts[i]
		wwg.Add(1)
		go func() {
			defer wwg.Done()
			restarts := 0
			lastStart := startedAt
			for {
				waitErr := cmd.Wait()
				ranFor := time.Since(lastStart)
				m.mu.RLock()
				stopping := entry.stopping || m.closed || m.stopGen[genKey] != entry.gen
				m.mu.RUnlock()
				if stopping {
					return
				}
				if waitErr != nil {
					errMu.Lock()
					if firstErr == nil {
						firstErr = waitErr
					}
					errMu.Unlock()
					m.log("php:"+key, "warn", fmt.Sprintf("PHP %s pool worker %d (port %d) exited unexpectedly: %v", version, idx, wPort, waitErr))
					m.notifyState("php:"+key, "crashed", fmt.Sprintf("PHP %s pool worker %d exited unexpectedly: %v", version, idx, wPort))
				} else {
					m.log("php:"+key, "warn", fmt.Sprintf("PHP %s pool worker %d (port %d) exited unexpectedly", version, idx, wPort))
					m.notifyState("php:"+key, "crashed", fmt.Sprintf("PHP %s pool worker %d (port %d) exited unexpectedly", version, idx, wPort))
				}
				if ranFor >= stableRunResetAfter {
					restarts = 0
				}
				newCmd, ok := m.restartPoolWorkerWithBackoff(key, version, cleanExe, entry, idx, wPort, bindAddr, maxBytes, keep, fallbackJob, &restarts)
				if !ok {
					return
				}
				cmd = newCmd
				lastStart = time.Now()
			}
		}()
	}
	wwg.Wait()

	m.mu.Lock()
	job := entry.job
	entry.job = nil
	wasStopping := entry.stopping
	if m.phpPools[key] == entry {
		delete(m.phpPools, key)
		if firstErr != nil && !wasStopping {
			if m.poolErrs == nil {
				m.poolErrs = make(map[string]string)
			}
			m.poolErrs[key] = firstErr.Error()
		}
	}
	m.mu.Unlock()
	if popped := m.popPoolRuntime(key); popped != nil && popped.lbListener != nil {
		_ = popped.lbListener.Close()
	}
	if job != nil {
		_ = job.Close()
	}
	if wasStopping {
		m.log("php:"+key, "info", fmt.Sprintf("stopped PHP %s pool", version))
	}
}
