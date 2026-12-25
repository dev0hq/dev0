package app

import (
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
}
