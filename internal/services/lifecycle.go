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
