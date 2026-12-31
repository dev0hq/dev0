package services

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/ports"
	"github.com/dev0hq/dev0/internal/runtimescan"
	"github.com/dev0hq/dev0/internal/winproc"
)

func cloneServiceStatuses(in []ServiceStatus) []ServiceStatus {
	out := make([]ServiceStatus, len(in))
	copy(out, in)
	for i := range out {
		if len(out[i].Ports) > 0 {
			out[i].Ports = append([]int(nil), out[i].Ports...)
		}
		if len(out[i].Candidates) > 0 {
			out[i].Candidates = append([]runtimescan.DetectedBinary(nil), out[i].Candidates...)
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
					probeTimeout := 150 * time.Millisecond
					if strings.HasPrefix(ht.probe, "cmd:") {
						probeTimeout = 1500 * time.Millisecond
					}
					ok, latencyMs := ProbeHealthWithLatency(ht.probe, bindAddr, probeTimeout)
					out[ht.idx].Healthy = &ok
					out[ht.idx].ProbeLatencyMs = latencyMs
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
	cands := append([]runtimescan.DetectedBinary(nil), m.candidates[mf.ID]...)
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
