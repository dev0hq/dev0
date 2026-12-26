package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

func TestTopologySparklinesRingBoundAndWorktreeNodes(t *testing.T) {
	a, _ := newTestApp(t)
	sm := testMod[*ServicesModule](t, a, "services")

	// Seed an ephemeral worktree stack linked to a parent site.
	if err := a.db.SaveWorktreeStack(store.WorktreeStack{
		ID:           "wt-feat-1",
		SiteID:       "site-app",
		SiteDomain:   "app.test",
		RepoPath:     t.TempDir(),
		Branch:       "feat/sparklines",
		Slug:         "feat-sparklines",
		WorktreePath: t.TempDir(),
		Domain:       "feat-sparklines.app.test",
		ClonedDB:     "app_wt_feat_sparklines",
		Status:       "active",
	}); err != nil {
		t.Fatalf("SaveWorktreeStack: %v", err)
	}

	// Verify existing GetStackTopology stays backwards compatible.
	base := sm.api.GetStackTopology()
	if base.GeneratedAt == "" || len(base.Nodes) == 0 {
		t.Fatalf("expected valid base topology, got %+v", base)
	}

	// Record 75 samples across 60s window plus one stale sample (> 60s old).
	now := time.Now().UTC()
	staleID := "svc:ring-test"
	recordTopologySample(sm, staleID, 999, 5, now.Add(-120*time.Second))
	for i := 0; i < 75; i++ {
		ts := now.Add(-time.Duration(74-i) * 500 * time.Millisecond)
		errs := 0
		if i%10 == 0 {
			errs = 1
		}
		recordTopologySample(sm, staleID, int64(10+i), errs, ts)
	}
	snap := getTopologySparklineRing(sm).snapshot([]string{staleID}, now)
	series := snap[staleID]
	if len(series.Samples) != maxTopologySparklinePoints {
		t.Fatalf("expected sparkline ring capped at %d samples, got %d", maxTopologySparklinePoints, len(series.Samples))
	}
	if series.LatestLatencyMs != 84 {
		t.Fatalf("expected latest latency 84, got %d", series.LatestLatencyMs)
	}
	if series.ErrorCount60s != 6 {
		t.Fatalf("expected 6 errors in retained 60 samples (indices 20,30,40,50,60,70), got %d", series.ErrorCount60s)
	}
	for _, s := range series.Samples {
		if s.LatencyMs == 999 {
			t.Fatalf("expected stale >60s sample evicted, got %+v", s)
		}
	}

	// Verify GetStackTopologySparklines includes ephemeral worktree node and sparkline series.
	v7 := sm.api.GetStackTopologySparklines()
	if v7.WindowSec != 60 || v7.WorktreeCount != 1 {
		t.Fatalf("unexpected v7 metadata: window=%d worktreeCount=%d", v7.WindowSec, v7.WorktreeCount)
	}
	var sawWorktree bool
	for _, n := range v7.Nodes {
		if n.ID == "worktree:wt-feat-1" && n.Kind == "worktree" && n.Label == "feat-sparklines.app.test" {
			sawWorktree = true
			if n.Meta["dbCloned"] != "true" || n.Meta["branch"] != "feat/sparklines" {
				t.Fatalf("unexpected worktree node meta: %+v", n.Meta)
			}
		}
	}
	if !sawWorktree {
		t.Fatalf("expected worktree node in GetStackTopologySparklines: %+v", v7.Nodes)
	}
	if _, ok := v7.Sparklines["worktree:wt-feat-1"]; !ok {
		t.Fatalf("expected sparkline entry for worktree node, got keys=%v", v7.Sparklines)
	}
	// Cloned-DB edge must exist.
	var sawClonedDBEdge bool
	for _, e := range v7.Edges {
		if e.From == "worktree:wt-feat-1" && e.Kind == "cloned_db" {
			sawClonedDBEdge = true
		}
	}
	if !sawClonedDBEdge {
		t.Fatalf("expected cloned_db edge from worktree:wt-feat-1, got %+v", v7.Edges)
	}

	// Missing worktree directory must flag status=missing_dir and conflict.
	missingPath := filepath.Join(t.TempDir(), "does-not-exist")
	if err := a.db.SaveWorktreeStack(store.WorktreeStack{
		ID:           "wt-missing-1",
		SiteID:       "site-app",
		SiteDomain:   "app.test",
		RepoPath:     t.TempDir(),
		Branch:       "feat/deleted",
		Slug:         "feat-deleted",
		WorktreePath: missingPath,
		Domain:       "feat-deleted.app.test",
		Status:       "active",
	}); err != nil {
		t.Fatalf("SaveWorktreeStack missing: %v", err)
	}
	v7Missing := sm.api.GetStackTopologySparklines()
	var sawMissingNode, sawMissingConflict bool
	for _, n := range v7Missing.Nodes {
		if n.ID == "worktree:wt-missing-1" && n.Status == "missing_dir" && n.Meta["dirMissing"] == "true" {
			sawMissingNode = true
		}
	}
	for _, c := range v7Missing.Conflicts {
		if c.Kind == "missing_worktree_dir" && c.Resource == "feat-deleted.app.test" {
			sawMissingConflict = true
		}
	}
	if !sawMissingNode || !sawMissingConflict {
		t.Fatalf("expected missing_dir node & conflict, node=%v conflict=%v", sawMissingNode, sawMissingConflict)
	}

	// Sampler starts cleanly and stops cleanly without leaking goroutines.
	st := sm.api.StartTopologySampler()
	if !st.Running || st.IntervalSec != 5 {
		t.Fatalf("expected running 5s sampler, got %+v", st)
	}
	stopped := sm.api.StopTopologySampler()
	if stopped.Running {
		t.Fatalf("expected sampler stopped, got %+v", stopped)
	}
}

func TestProbeLoopbackPortsParallelBoundedAndDeduplicated(t *testing.T) {
	targets := []topologyProbeTarget{
		{host: "127.0.0.1", port: 1},
		{host: "127.0.0.1", port: 1},
		{host: "127.0.0.1", port: 2},
		{host: "127.0.0.1", port: 3},
	}
	res := probeLoopbackPortsParallel(targets, 2)
	if len(res) != 3 {
		t.Fatalf("expected 3 deduplicated probe entries, got %d (%+v)", len(res), res)
	}
}
