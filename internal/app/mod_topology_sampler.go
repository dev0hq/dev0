package app

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const topologySamplerInterval = 5 * time.Second

// TopologySamplerStatus reports live state of the 5-second background sparkline sampler.
type TopologySamplerStatus struct {
	Running       bool   `json:"running"`
	IntervalSec   int    `json:"intervalSec"`
	LastSampledAt string `json:"lastSampledAt,omitempty"`
	SamplesTaken  int64  `json:"samplesTaken"`
}

type topologySampler struct {
	mu            sync.Mutex
	cancel        context.CancelFunc
	done          chan struct{}
	running       atomic.Bool
	samplesTaken  atomic.Int64
	lastSampledNs atomic.Int64
}

var topologySamplers sync.Map // map[*ServicesModule]*topologySampler

func getOrCreateTopologySampler(m *ServicesModule) *topologySampler {
	if v, ok := topologySamplers.Load(m); ok {
		return v.(*topologySampler)
	}
	s := &topologySampler{}
	actual, _ := topologySamplers.LoadOrStore(m, s)
	return actual.(*topologySampler)
}

func (s *topologySampler) status() TopologySamplerStatus {
	st := TopologySamplerStatus{
		Running:      s.running.Load(),
		IntervalSec:  int(topologySamplerInterval / time.Second),
		SamplesTaken: s.samplesTaken.Load(),
	}
	if ns := s.lastSampledNs.Load(); ns > 0 {
		st.LastSampledAt = time.Unix(0, ns).UTC().Format(time.RFC3339)
	}
	return st
}

func sampleTopologyOnce(api *ServicesAPI, m *ServicesModule, now time.Time) {
	if api == nil || m == nil {
		return
	}
	topo := api.GetStackTopology()
	if _, deps, err := m.state(); err == nil {
		appendWorktreeTopologyNodes(&topo, deps)
	}
	ring := getTopologySparklineRing(m)
	for _, n := range topo.Nodes {
		ring.record(n.ID, n.LatencyMs, nodeErrorSignal(n), now)
	}
	s := getOrCreateTopologySampler(m)
	s.samplesTaken.Add(1)
	s.lastSampledNs.Store(now.UTC().UnixNano())
}

// ensureTopologySamplerStarted launches a single 5-second background sampler per ServicesModule
// that exits cleanly when deps.StopCtx is cancelled or stopTopologySampler is called.
func ensureTopologySamplerStarted(m *ServicesModule, deps Deps) TopologySamplerStatus {
	if m == nil {
		return TopologySamplerStatus{IntervalSec: int(topologySamplerInterval / time.Second)}
	}
	s := getOrCreateTopologySampler(m)
	s.mu.Lock()
	if s.running.Load() {
		st := s.status()
		s.mu.Unlock()
		return st
	}
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.running.Store(true)
	st := s.status()
	s.mu.Unlock()

	go func() {
		defer close(done)
		defer s.running.Store(false)
		ticker := time.NewTicker(topologySamplerInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case tickNow := <-ticker.C:
				if _, _, err := m.state(); err != nil {
					return
				}
				sampleTopologyOnce(m.api, m, tickNow.UTC())
			}
		}
	}()
	return st
}

// StopTopologySampler stops the background sparkline sampler for m and waits for clean exit.
// Call this from ServicesModule.Close().
func StopTopologySampler(m *ServicesModule) TopologySamplerStatus {
	return stopTopologySampler(m)
}

// stopTopologySampler stops the background sparkline sampler and waits for clean exit.
func stopTopologySampler(m *ServicesModule) TopologySamplerStatus {
	if m == nil {
		return TopologySamplerStatus{IntervalSec: int(topologySamplerInterval / time.Second)}
	}
	s := getOrCreateTopologySampler(m)
	s.mu.Lock()
	cancel := s.cancel
	done := s.done
	s.cancel = nil
	s.done = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	return s.status()
}

// StartTopologySampler starts the 5-second background sparkline sampler for this ServicesModule.
func (api *ServicesAPI) StartTopologySampler() TopologySamplerStatus {
	_, deps, err := api.m.state()
	if err != nil {
		return TopologySamplerStatus{IntervalSec: int(topologySamplerInterval / time.Second)}
	}
	return ensureTopologySamplerStarted(api.m, deps)
}

// StopTopologySampler stops the 5-second background sparkline sampler and waits for exit.
func (api *ServicesAPI) StopTopologySampler() TopologySamplerStatus {
	return stopTopologySampler(api.m)
}

// GetTopologySamplerStatus reports whether the 5-second sparkline sampler is running.
func (api *ServicesAPI) GetTopologySamplerStatus() TopologySamplerStatus {
	return getOrCreateTopologySampler(api.m).status()
}
