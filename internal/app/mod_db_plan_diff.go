package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

const maxPlanDriftRing = 30

type planDriftStore struct {
	mu        sync.Mutex
	baselines map[string]db.PlanDriftSnapshot
	alerts    []db.PlanDriftReport
}

var dbPlanDriftStores sync.Map

func (m *DBModule) driftStore() *planDriftStore {
	if v, ok := dbPlanDriftStores.Load(m); ok {
		return v.(*planDriftStore)
	}
	ds := &planDriftStore{baselines: make(map[string]db.PlanDriftSnapshot)}
	actual, _ := dbPlanDriftStores.LoadOrStore(m, ds)
	return actual.(*planDriftStore)
}

// DiffDBExplainPlans compares two captured ExplainPlanResult trees and reports cost, row,
// sequential-scan, and index-usage regressions.
func (api *DBAPI) DiffDBExplainPlans(baseline, candidate db.ExplainPlanResult) (db.ExplainPlanDiff, error) {
	if _, _, err := api.m.state(); err != nil {
		return db.ExplainPlanDiff{}, err
	}
	if len(baseline.Flat) == 0 && len(baseline.Root) == 0 {
		return db.ExplainPlanDiff{}, fmt.Errorf("baseline explain plan has no nodes")
	}
	if len(candidate.Flat) == 0 && len(candidate.Root) == 0 {
		return db.ExplainPlanDiff{}, fmt.Errorf("candidate explain plan has no nodes")
	}
	return db.DiffExplainPlans(baseline, candidate), nil
}

// CaptureDBPlanDriftSnapshot captures a SQLite schema fingerprint and EXPLAIN QUERY PLAN snapshot
// for connID, storing it as the active baseline if none exists or replaceBaseline is true.
func (api *DBAPI) CaptureDBPlanDriftSnapshot(connID, label string, trackedQueries []db.PlanDriftQueryEntry, replaceBaseline bool) (db.PlanDriftSnapshot, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	c, pw, err := deps.ResolveConn(strings.TrimSpace(connID))
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	if !strings.EqualFold(strings.TrimSpace(c.Engine), "sqlite") {
		return db.PlanDriftSnapshot{}, fmt.Errorf("plan drift snapshots currently support SQLite connections (got %q)", c.Engine)
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	snap, err := api.m.sqlMgr.CaptureSQLitePlanDriftSnapshot(ctx, c, pw, "", label, trackedQueries)
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	ds := api.m.driftStore()
	ds.mu.Lock()
	if replaceBaseline || ds.baselines[connID].ID == "" {
		ds.baselines[connID] = snap
	}
	ds.mu.Unlock()
	return snap, nil
}

// RunDBPlanDriftCheck compares the current SQLite schema and tracked EXPLAIN plans against the
// recorded baseline for connID, recording any drift or regression report into the local alert ring.
func (api *DBAPI) RunDBPlanDriftCheck(connID string, trackedQueries []db.PlanDriftQueryEntry) (db.PlanDriftReport, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.PlanDriftReport{}, err
	}
	c, pw, err := deps.ResolveConn(strings.TrimSpace(connID))
	if err != nil {
		return db.PlanDriftReport{}, err
	}
	if !strings.EqualFold(strings.TrimSpace(c.Engine), "sqlite") {
		return db.PlanDriftReport{}, fmt.Errorf("plan drift checks currently support SQLite connections (got %q)", c.Engine)
	}
	ds := api.m.driftStore()
	ds.mu.Lock()
	base, hasBase := ds.baselines[connID]
	ds.mu.Unlock()
	if !hasBase {
		return db.PlanDriftReport{}, fmt.Errorf("no baseline plan drift snapshot recorded for connection %q", connID)
	}
	if len(trackedQueries) == 0 && len(base.Queries) > 0 {
		trackedQueries = make([]db.PlanDriftQueryEntry, 0, len(base.Queries))
		for _, q := range base.Queries {
			trackedQueries = append(trackedQueries, db.PlanDriftQueryEntry{Name: q.Name, SQL: q.SQL})
		}
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	cand, err := api.m.sqlMgr.CaptureSQLitePlanDriftSnapshot(ctx, c, pw, "", "check", trackedQueries)
	if err != nil {
		return db.PlanDriftReport{}, err
	}
	report := db.ComparePlanDriftSnapshots(base, cand)
	ds.mu.Lock()
	ds.alerts = append(ds.alerts, report)
	if len(ds.alerts) > maxPlanDriftRing {
		overflow := len(ds.alerts) - maxPlanDriftRing
		copy(ds.alerts, ds.alerts[overflow:])
		ds.alerts = ds.alerts[:maxPlanDriftRing]
	}
	ds.mu.Unlock()
	if report.Verdict == "regression" && deps.Log != nil {
		deps.Log("db", "warn", fmt.Sprintf("Plan drift regression on %s: %s", c.Label, report.Summary))
	}
	return report, nil
}

// ListDBPlanDriftAlerts returns recent SQLite schema/EXPLAIN plan drift reports (newest first).
func (api *DBAPI) ListDBPlanDriftAlerts() []db.PlanDriftReport {
	if _, _, err := api.m.state(); err != nil {
		return []db.PlanDriftReport{}
	}
	ds := api.m.driftStore()
	ds.mu.Lock()
	defer ds.mu.Unlock()
	out := make([]db.PlanDriftReport, 0, len(ds.alerts))
	for i := len(ds.alerts) - 1; i >= 0; i-- {
		out = append(out, ds.alerts[i])
	}
	return out
}
