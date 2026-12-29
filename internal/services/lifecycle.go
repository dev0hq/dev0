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
		// #nosec G602 -- pick is an index into manifests (same len as placed/indegree).
		out = append(out, manifests[pick])
		for _, nextIdx := range dependents[pick] {
			indegree[nextIdx]--
		}
	}
	return out, nil
}

var (
	dependencyReadyTimeout = 10 * time.Second
	dependencyPollInterval = 100 * time.Millisecond
)

// collectDependencyOrder returns targetID and its transitive dependencies in topological order
// (dependencies first, target last) and errors on dependency cycles.
func collectDependencyOrder(manifests []config.ServiceManifest, targetID string) ([]config.ServiceManifest, error) {
	byID := make(map[string]config.ServiceManifest, len(manifests))
	for _, mf := range manifests {
		byID[mf.ID] = mf
	}
	if _, ok := byID[targetID]; !ok {
		return nil, fmt.Errorf("unknown service %q", targetID)
	}
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(manifests))
	var order []config.ServiceManifest
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case visiting:
			return fmt.Errorf("cyclic dependsOn detected involving %q", id)
		case visited:
			return nil
		}
		mf, ok := byID[id]
		if !ok {
			return nil
		}
		state[id] = visiting
		for _, depID := range mf.DependsOn {
			if depID == "" || depID == id {
				continue
			}
			if _, exists := byID[depID]; !exists {
				continue
			}
			if err := visit(depID); err != nil {
				return err
			}
		}
		state[id] = visited
		order = append(order, mf)
		return nil
	}
	if err := visit(targetID); err != nil {
		return nil, err
	}
	return order, nil
}

func (m *Manager) waitForServiceReady(mf config.ServiceManifest, activePort int, timeout time.Duration) bool {
	pollInterval := dependencyPollInterval
	var initialDelay time.Duration
	rawProbe := mf.HealthProbe
	if mf.Readiness != nil {
		if strings.TrimSpace(mf.Readiness.Probe) != "" {
			rawProbe = mf.Readiness.Probe
		}
		if mf.Readiness.TimeoutSec > 0 {
			timeout = time.Duration(mf.Readiness.TimeoutSec) * time.Second
		}
		if mf.Readiness.IntervalMs >= 50 {
			pollInterval = time.Duration(mf.Readiness.IntervalMs) * time.Millisecond
		}
		if mf.Readiness.InitialDelayMs > 0 {
			initialDelay = time.Duration(mf.Readiness.InitialDelayMs) * time.Millisecond
		}
	}
	if timeout <= 0 {
		timeout = dependencyReadyTimeout
	}
	m.mu.RLock()
	bindAddr := m.bindAddr
	stopCh := m.stopCh
	m.mu.RUnlock()

	probe := ""
	if rawProbe != "" {
		probe = renderProbe(rawProbe, m.templateVars(mf, activePort, bindAddr))
	} else if activePort > 0 {
		probe = fmt.Sprintf("tcp:%d", activePort)
	}
	if probe == "" {
		return true
	}

	if initialDelay > 0 {
		select {
		case <-stopCh:
			return false
		case <-time.After(min(initialDelay, timeout)):
		}
	}

	deadline := time.Now().Add(timeout)
	for {
		m.mu.RLock()
		closed := m.closed
		proc := m.procs[mf.ID]
		m.mu.RUnlock()
		if closed || proc == nil {
			return false
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return false
		}
		probeTimeout := min(remain, 500*time.Millisecond)
		if strings.HasPrefix(probe, "cmd:") {
			probeTimeout = min(remain, 1500*time.Millisecond)
		}
		if ProbeHealth(probe, bindAddr, probeTimeout) {
			return true
		}
		waitStep := min(pollInterval, time.Until(deadline))
		if waitStep <= 0 {
			return false
		}
		select {
		case <-stopCh:
			return false
		case <-time.After(waitStep):
		}
	}
}

// Start launches a managed service (first starting and waiting on any declared DependsOn dependencies)
// using its rendered ArgsTemplate inside a per-service Job Object.
func (m *Manager) Start(id string) (ServiceStatus, error) {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	m.mu.RUnlock()

	order, err := collectDependencyOrder(manifests, id)
	if err != nil {
		return ServiceStatus{}, err
	}
	for i := 0; i < len(order)-1; i++ {
		depMF := order[i]
		m.mu.RLock()
		depSt, depProc := m.serviceMetaLocked(depMF)
		m.mu.RUnlock()
		activePort := depSt.ActivePort
		if depProc == nil {
			startedSt, sErr := m.startManifest(depMF)
			if sErr != nil {
				return ServiceStatus{}, fmt.Errorf("start dependency %q for %q: %w", depMF.ID, id, sErr)
			}
			activePort = startedSt.ActivePort
		} else if depProc.port > 0 {
			activePort = depProc.port
		}
		if !m.waitForServiceReady(depMF, activePort, dependencyReadyTimeout) {
			err := fmt.Errorf("dependency %q did not become ready within %s", depMF.ID, dependencyReadyTimeout)
			m.log(id, "warn", err.Error())
			return ServiceStatus{}, err
		}
	}
	mf := order[len(order)-1]
	return m.startManifest(mf)
}

func (m *Manager) startManifest(mf config.ServiceManifest) (ServiceStatus, error) {
	m.mu.Lock()
	m.stopGen[mf.ID]++
	gen := m.stopGen[mf.ID]
	m.restarts[mf.ID] = 0
	m.mu.Unlock()
	return m.startManifestWithGen(mf, gen, true)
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
		if !gracefulSent && strings.TrimSpace(mf.GracefulStopSignal) != "" {
			gracefulSent = winproc.SendSignal(cmd, mf.GracefulStopSignal)
		}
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

// StartAll starts all auto-start services in topological dependsOn order, waiting for
// declared dependencies to pass readiness probes (bounded by dependencyReadyTimeout).
func (m *Manager) StartAll() []ServiceStatus {
	m.mu.RLock()
	manifests := append([]config.ServiceManifest(nil), m.manifests...)
	m.mu.RUnlock()

	ordered, err := topologicalOrder(manifests)
	if err != nil {
		m.log("services", "warn", fmt.Sprintf("%v; using manifest order", err))
	}
	byID := make(map[string]config.ServiceManifest, len(ordered))
	for _, mf := range ordered {
		byID[mf.ID] = mf
	}
	readyDeps := make(map[string]bool, len(ordered))
	failedDeps := make(map[string]bool, len(ordered))

	for _, mf := range ordered {
		if !shouldAutoStart(mf) {
			continue
		}
		depBlocked := false
		for _, depID := range mf.DependsOn {
			depMF, known := byID[depID]
			if !known {
				continue
			}
			if failedDeps[depID] {
				m.log(mf.ID, "warn", fmt.Sprintf("skipping %s: dependency %s failed readiness", mf.Name, depID))
				depBlocked = true
				break
			}
			if readyDeps[depID] {
				continue
			}
			m.mu.RLock()
			depSt, depProc := m.serviceMetaLocked(depMF)
			m.mu.RUnlock()
			depPort := depSt.ActivePort
			if depProc == nil {
				if depSt.BinaryPath == "" {
					m.log(mf.ID, "warn", fmt.Sprintf("skipping %s: dependency %s binary missing", mf.Name, depID))
					failedDeps[depID] = true
					depBlocked = true
					break
				}
				startedDep, dErr := m.startManifest(depMF)
				if dErr != nil {
					m.log(mf.ID, "warn", fmt.Sprintf("skipping %s: dependency %s failed to start: %v", mf.Name, depID, dErr))
					failedDeps[depID] = true
					depBlocked = true
					break
				}
				depPort = startedDep.ActivePort
			} else if depProc.port > 0 {
				depPort = depProc.port
			}
			if !m.waitForServiceReady(depMF, depPort, dependencyReadyTimeout) {
				m.log(mf.ID, "warn", fmt.Sprintf("skipping %s: dependency %s not ready within %s", mf.Name, depID, dependencyReadyTimeout))
				failedDeps[depID] = true
				depBlocked = true
				break
			}
			readyDeps[depID] = true
		}
		if depBlocked {
			failedDeps[mf.ID] = true
			continue
		}
		m.mu.RLock()
		st, proc := m.serviceMetaLocked(mf)
		m.mu.RUnlock()
		if proc != nil || st.BinaryPath == "" || st.LastError != "" {
			continue
		}
		if _, sErr := m.startManifest(mf); sErr != nil {
			failedDeps[mf.ID] = true
		}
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
