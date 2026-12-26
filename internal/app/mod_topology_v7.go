package app

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	topologySparklineWindowSec = 60
	maxTopologySparklinePoints = 60
	maxTopologySparklineNodes  = 256
)

// TopologySparklineSample captures one latency and error-count point in a node's 60s ring buffer.
type TopologySparklineSample struct {
	TS        string `json:"ts"`
	LatencyMs int64  `json:"latencyMs"`
	Errors    int    `json:"errors"`
}

// TopologyNodeSparkline exposes the bounded 60s sparkline series for a topology node.
type TopologyNodeSparkline struct {
	NodeID          string                    `json:"nodeId"`
	Samples         []TopologySparklineSample `json:"samples"`
	LatestLatencyMs int64                     `json:"latestLatencyMs"`
	ErrorCount60s   int                       `json:"errorCount60s"`
}

// StackTopologyV7 extends StackTopology with 60s per-node sparklines and ephemeral worktree nodes.
type StackTopologyV7 struct {
	StackTopology
	Sparklines    map[string]TopologyNodeSparkline `json:"sparklines"`
	WorktreeCount int                              `json:"worktreeCount"`
	WindowSec     int                              `json:"windowSec"`
}

type topologySampleInternal struct {
	ts        time.Time
	latencyMs int64
	errors    int
}

type topologySparklineRing struct {
	mu    sync.Mutex
	nodes map[string][]topologySampleInternal
}

var topologySparklineRings sync.Map

func getTopologySparklineRing(m *ServicesModule) *topologySparklineRing {
	if v, ok := topologySparklineRings.Load(m); ok {
		return v.(*topologySparklineRing)
	}
	r := &topologySparklineRing{nodes: make(map[string][]topologySampleInternal)}
	actual, _ := topologySparklineRings.LoadOrStore(m, r)
	return actual.(*topologySparklineRing)
}

func (r *topologySparklineRing) record(nodeID string, latencyMs int64, errors int, now time.Time) {
	if r == nil || strings.TrimSpace(nodeID) == "" {
		return
	}
	if latencyMs < 0 {
		latencyMs = 0
	}
	if errors < 0 {
		errors = 0
	}
	cutoff := now.Add(-topologySparklineWindowSec * time.Second)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nodes == nil {
		r.nodes = make(map[string][]topologySampleInternal)
	}
	if _, exists := r.nodes[nodeID]; !exists && len(r.nodes) >= maxTopologySparklineNodes {
		// Evict oldest empty/stale node key so the map stays strictly bounded.
		var evictKey string
		var oldest time.Time
		for k, s := range r.nodes {
			if len(s) == 0 {
				evictKey = k
				break
			}
			last := s[len(s)-1].ts
			if oldest.IsZero() || last.Before(oldest) {
				oldest = last
				evictKey = k
			}
		}
		if evictKey != "" {
			delete(r.nodes, evictKey)
		}
	}

	prev := r.nodes[nodeID]
	kept := prev[:0]
	for _, s := range prev {
		if !s.ts.Before(cutoff) {
			kept = append(kept, s)
		}
	}
	kept = append(kept, topologySampleInternal{
		ts:        now.UTC(),
		latencyMs: latencyMs,
		errors:    errors,
	})
	if len(kept) > maxTopologySparklinePoints {
		overflow := len(kept) - maxTopologySparklinePoints
		copy(kept, kept[overflow:])
		kept = kept[:maxTopologySparklinePoints]
	}
	out := make([]topologySampleInternal, len(kept))
	copy(out, kept)
	r.nodes[nodeID] = out
}

func (r *topologySparklineRing) snapshot(nodeIDs []string, now time.Time) map[string]TopologyNodeSparkline {
	out := make(map[string]TopologyNodeSparkline, len(nodeIDs))
	if r == nil {
		return out
	}
	cutoff := now.Add(-topologySparklineWindowSec * time.Second)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range nodeIDs {
		raw := r.nodes[id]
		samples := make([]TopologySparklineSample, 0, len(raw))
		errSum := 0
		var latestLat int64
		for _, s := range raw {
			if s.ts.Before(cutoff) {
				continue
			}
			samples = append(samples, TopologySparklineSample{
				TS:        s.ts.UTC().Format(time.RFC3339),
				LatencyMs: s.latencyMs,
				Errors:    s.errors,
			})
			latestLat = s.latencyMs
			errSum += s.errors
		}
		out[id] = TopologyNodeSparkline{
			NodeID:          id,
			Samples:         samples,
			LatestLatencyMs: latestLat,
			ErrorCount60s:   errSum,
		}
	}
	return out
}

func recordTopologySample(m *ServicesModule, nodeID string, latencyMs int64, errors int, now time.Time) {
	if m == nil {
		return
	}
	getTopologySparklineRing(m).record(nodeID, latencyMs, errors, now)
}

func appendWorktreeTopologyNodes(topo *StackTopology, deps Deps) int {
	if topo == nil || deps.DB == nil || deps.DB.SQL() == nil {
		return 0
	}
	stacks, err := deps.DB.ListWorktreeStacks("")
	if err != nil || len(stacks) == 0 {
		return 0
	}
	proxyNodeID := ""
	proxyActive := false
	for _, n := range topo.Nodes {
		if n.Kind == "proxy" {
			proxyNodeID = n.ID
			proxyActive = strings.EqualFold(n.Status, "running")
			break
		}
	}
	existingNodes := make(map[string]bool, len(topo.Nodes))
	for _, n := range topo.Nodes {
		existingNodes[n.ID] = true
	}

	added := 0
	for _, wt := range stacks {
		nodeID := "worktree:" + wt.ID
		if existingNodes[nodeID] {
			continue
		}
		existingNodes[nodeID] = true
		status := strings.TrimSpace(wt.Status)
		if status == "" {
			status = "active"
		}
		dirMissing := false
		if strings.TrimSpace(wt.WorktreePath) != "" {
			if info, serr := os.Stat(wt.WorktreePath); serr != nil || !info.IsDir() {
				dirMissing = true
				status = "missing_dir"
			}
		}
		hasClonedDB := wt.ClonedDB != "" || wt.ClonedDBPath != ""
		detail := wt.Branch
		if dirMissing {
			detail = fmt.Sprintf("%s · dir missing", wt.Branch)
		} else if hasClonedDB {
			detail = fmt.Sprintf("%s · db cloned", wt.Branch)
		}
		topo.Nodes = append(topo.Nodes, TopologyNode{
			ID:     nodeID,
			Kind:   "worktree",
			Label:  store.Redact(wt.Domain),
			Status: status,
			Detail: store.Redact(detail),
			Meta: map[string]string{
				"siteDomain": wt.SiteDomain,
				"branch":     wt.Branch,
				"slug":       wt.Slug,
				"dbCloned":   strconv.FormatBool(hasClonedDB),
				"dirMissing": strconv.FormatBool(dirMissing),
				"tlsEnabled": strconv.FormatBool(wt.TLSEnabled),
			},
		})
		if dirMissing {
			topo.Conflicts = append(topo.Conflicts, TopologyConflict{
				Kind:     "missing_worktree_dir",
				Severity: "warn",
				Resource: store.Redact(wt.Domain),
				Message:  fmt.Sprintf("Worktree directory missing for %s (%s)", store.Redact(wt.Domain), store.Redact(filepath.Base(wt.WorktreePath))),
				Nodes:    []string{nodeID},
			})
		}
		parentNodeID := "site:" + wt.SiteDomain
		if existingNodes[parentNodeID] {
			topo.Edges = append(topo.Edges, TopologyEdge{
				ID:     fmt.Sprintf("e:%s->%s", parentNodeID, nodeID),
				From:   parentNodeID,
				To:     nodeID,
				Label:  wt.Branch,
				Kind:   "worktree",
				Active: strings.EqualFold(status, "active"),
			})
		}
		if hasClonedDB {
			cloneLabel := wt.ClonedDB
			if cloneLabel == "" {
				cloneLabel = filepath.Base(wt.ClonedDBPath)
			}
			targetDBNodeID := ""
			if wt.DBConnID != "" {
				cand := "db:" + wt.DBConnID
				if existingNodes[cand] {
					targetDBNodeID = cand
				}
			}
			if targetDBNodeID == "" {
				targetDBNodeID = "db:clone:" + wt.ID
				if !existingNodes[targetDBNodeID] {
					existingNodes[targetDBNodeID] = true
					cloneStatus := "active"
					if dirMissing {
						cloneStatus = "stale"
					}
					topo.Nodes = append(topo.Nodes, TopologyNode{
						ID:     targetDBNodeID,
						Kind:   "db",
						Label:  store.Redact(cloneLabel),
						Status: cloneStatus,
						Detail: store.Redact(fmt.Sprintf("%s clone", wt.DBEngine)),
						Meta:   map[string]string{"cloned": "true", "worktreeId": wt.ID},
					})
				}
			}
			topo.Edges = append(topo.Edges, TopologyEdge{
				ID:     fmt.Sprintf("e:%s->%s", nodeID, targetDBNodeID),
				From:   nodeID,
				To:     targetDBNodeID,
				Label:  store.Redact(cloneLabel),
				Kind:   "cloned_db",
				Active: strings.EqualFold(status, "active"),
			})
		}
		if proxyNodeID != "" {
			topo.Edges = append(topo.Edges, TopologyEdge{
				ID:     fmt.Sprintf("e:%s->%s", nodeID, proxyNodeID),
				From:   nodeID,
				To:     proxyNodeID,
				Label:  "http",
				Kind:   "routes",
				Active: proxyActive && strings.EqualFold(status, "active"),
			})
		}
		added++
	}
	sort.Slice(topo.Nodes, func(i, j int) bool { return topo.Nodes[i].ID < topo.Nodes[j].ID })
	sort.Slice(topo.Edges, func(i, j int) bool { return topo.Edges[i].ID < topo.Edges[j].ID })
	return added
}

func nodeErrorSignal(n TopologyNode) int {
	st := strings.ToLower(strings.TrimSpace(n.Status))
	if st == "error" || st == "failed" || st == "crashed" || st == "unhealthy" || st == "missing_dir" {
		return 1
	}
	return 0
}

// GetStackTopologySparklines returns the live stack topology extended with ephemeral worktree
// stack nodes and a bounded 60-second sparkline ring (latency ms + error count) per node.
// The existing GetStackTopology RPC remains unchanged for backwards compatibility.
func (api *ServicesAPI) GetStackTopologySparklines() StackTopologyV7 {
	now := time.Now().UTC()
	base := api.GetStackTopology()
	out := StackTopologyV7{
		StackTopology: base,
		Sparklines:    map[string]TopologyNodeSparkline{},
		WindowSec:     topologySparklineWindowSec,
	}
	_, deps, err := api.m.state()
	if err != nil {
		return out
	}

	out.WorktreeCount = appendWorktreeTopologyNodes(&out.StackTopology, deps)

	// Record one fresh sample per node into the bounded 60s ring and attach sparkline snapshot.
	nodeIDs := make([]string, 0, len(out.Nodes))
	ring := getTopologySparklineRing(api.m)
	for _, n := range out.Nodes {
		nodeIDs = append(nodeIDs, n.ID)
		ring.record(n.ID, n.LatencyMs, nodeErrorSignal(n), now)
	}
	out.Sparklines = ring.snapshot(nodeIDs, now)
	ensureTopologySamplerStarted(api.m, deps)
	return out
}
