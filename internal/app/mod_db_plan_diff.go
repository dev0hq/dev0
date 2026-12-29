package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/db"
)

const maxPlanDriftRing = 30

type planDriftStore struct {
	mu        sync.Mutex
	hydrated  bool
	baselines map[string]db.PlanDriftSnapshot
	alerts    []db.PlanDriftReport
}

var dbPlanDriftStores sync.Map

func ensurePlanDriftTables(deps Deps) error {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	_, err := deps.DB.SQL().ExecContext(context.Background(), `
		CREATE TABLE IF NOT EXISTS db_plan_drift_baselines (
			conn_id TEXT PRIMARY KEY,
			snapshot_json TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS db_plan_drift_alerts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			conn_id TEXT NOT NULL DEFAULT '',
			verdict TEXT NOT NULL,
			report_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		);
	`)
	return err
}

func (m *DBModule) driftStore(deps Deps) *planDriftStore {
	var ds *planDriftStore
	if v, ok := dbPlanDriftStores.Load(m); ok {
		ds = v.(*planDriftStore)
	} else {
		fresh := &planDriftStore{baselines: make(map[string]db.PlanDriftSnapshot)}
		actual, _ := dbPlanDriftStores.LoadOrStore(m, fresh)
		ds = actual.(*planDriftStore)
	}
	ds.mu.Lock()
	defer ds.mu.Unlock()
	if !ds.hydrated && deps.DB != nil && deps.DB.SQL() != nil {
		if err := ensurePlanDriftTables(deps); err == nil {
			ds.hydrateLocked(deps)
		}
	}
	return ds
}

func (ds *planDriftStore) hydrateLocked(deps Deps) {
	ds.hydrated = true
	if rows, err := deps.DB.SQL().QueryContext(context.Background(), `SELECT conn_id, snapshot_json FROM db_plan_drift_baselines`); err == nil {
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var connID, raw string
			if rows.Scan(&connID, &raw) != nil {
				continue
			}
			var snap db.PlanDriftSnapshot
			if json.Unmarshal([]byte(raw), &snap) == nil && snap.ID != "" {
				ds.baselines[connID] = snap
			}
		}
		if err := rows.Err(); err != nil && deps.Log != nil {
			deps.Log("db", "warn", fmt.Sprintf("plan drift baseline hydrate error: %v", err))
		}
	}
	if rows, err := deps.DB.SQL().QueryContext(context.Background(),
		`SELECT report_json FROM db_plan_drift_alerts ORDER BY id DESC LIMIT ?`, maxPlanDriftRing,
	); err == nil {
		defer func() { _ = rows.Close() }()
		var rev []db.PlanDriftReport
		for rows.Next() {
			var raw string
			if rows.Scan(&raw) != nil {
				continue
			}
			var rep db.PlanDriftReport
			if json.Unmarshal([]byte(raw), &rep) == nil {
				rev = append(rev, rep)
			}
		}
		if err := rows.Err(); err != nil && deps.Log != nil {
			deps.Log("db", "warn", fmt.Sprintf("plan drift alert hydrate error: %v", err))
		}
		ds.alerts = make([]db.PlanDriftReport, 0, len(rev))
		for i := len(rev) - 1; i >= 0; i-- {
			ds.alerts = append(ds.alerts, rev[i])
		}
	}
}

func persistPlanDriftBaseline(deps Deps, connID string, snap db.PlanDriftSnapshot) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	if err := ensurePlanDriftTables(deps); err != nil {
		return
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return
	}
	_, _ = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO db_plan_drift_baselines(conn_id, snapshot_json, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(conn_id) DO UPDATE SET snapshot_json = excluded.snapshot_json, updated_at = excluded.updated_at`,
		connID, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
}

func persistPlanDriftAlert(deps Deps, connID string, rep db.PlanDriftReport) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	if err := ensurePlanDriftTables(deps); err != nil {
		return
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		return
	}
	_, _ = deps.DB.SQL().ExecContext(context.Background(),
		`INSERT INTO db_plan_drift_alerts(conn_id, verdict, report_json, created_at) VALUES(?, ?, ?, ?)`,
		connID, rep.Verdict, string(raw), time.Now().UTC().Format(time.RFC3339),
	)
	_, _ = deps.DB.SQL().ExecContext(context.Background(),
		`DELETE FROM db_plan_drift_alerts WHERE id NOT IN (SELECT id FROM db_plan_drift_alerts ORDER BY id DESC LIMIT ?)`,
		maxPlanDriftRing,
	)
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

// GetDBPlanDriftBaseline returns the persisted active baseline snapshot for connID, or nil if none exists.
func (api *DBAPI) GetDBPlanDriftBaseline(connID string) (*db.PlanDriftSnapshot, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	cid := strings.TrimSpace(connID)
	if cid == "" {
		return nil, nil
	}
	ds := api.m.driftStore(deps)
	ds.mu.Lock()
	snap, ok := ds.baselines[cid]
	ds.mu.Unlock()
	if !ok || snap.ID == "" {
		return nil, nil
	}
	return &snap, nil
}

func isSupportedPlanDriftEngine(engine string) bool {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case "sqlite", "postgres", "mysql", "mariadb", "mssql":
		return true
	default:
		return false
	}
}

// CaptureDBPlanDriftSnapshot captures a schema fingerprint and EXPLAIN plan snapshot for connID
// across SQLite, PostgreSQL, MySQL/MariaDB, and MSSQL, storing it as the active baseline if none
// exists or replaceBaseline is true.
func (api *DBAPI) CaptureDBPlanDriftSnapshot(connID, label string, trackedQueries []db.PlanDriftQueryEntry, replaceBaseline bool) (db.PlanDriftSnapshot, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	cid := strings.TrimSpace(connID)
	c, pw, err := deps.ResolveConn(cid)
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	if !isSupportedPlanDriftEngine(c.Engine) {
		return db.PlanDriftSnapshot{}, fmt.Errorf("plan drift snapshots do not support engine %q", c.Engine)
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	snap, err := api.m.sqlMgr.CapturePlanDriftSnapshot(ctx, c, pw, "", label, trackedQueries)
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	ds := api.m.driftStore(deps)
	saved := false
	ds.mu.Lock()
	if replaceBaseline || ds.baselines[cid].ID == "" {
		ds.baselines[cid] = snap
		saved = true
	}
	ds.mu.Unlock()
	if saved {
		persistPlanDriftBaseline(deps, cid, snap)
	}
	return snap, nil
}

// RunDBPlanDriftCheck compares the current schema and tracked EXPLAIN plans against the
// recorded baseline for connID across SQLite, PostgreSQL, MySQL/MariaDB, and MSSQL,
// recording any drift or regression report into the local alert ring.
func (api *DBAPI) RunDBPlanDriftCheck(connID string, trackedQueries []db.PlanDriftQueryEntry) (db.PlanDriftReport, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.PlanDriftReport{}, err
	}
	cid := strings.TrimSpace(connID)
	c, pw, err := deps.ResolveConn(cid)
	if err != nil {
		return db.PlanDriftReport{}, err
	}
	if !isSupportedPlanDriftEngine(c.Engine) {
		return db.PlanDriftReport{}, fmt.Errorf("plan drift checks do not support engine %q", c.Engine)
	}
	ds := api.m.driftStore(deps)
	ds.mu.Lock()
	base, hasBase := ds.baselines[cid]
	ds.mu.Unlock()
	if !hasBase {
		return db.PlanDriftReport{}, fmt.Errorf("no baseline plan drift snapshot recorded for connection %q", cid)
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
	cand, err := api.m.sqlMgr.CapturePlanDriftSnapshot(ctx, c, pw, "", "check", trackedQueries)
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
	persistPlanDriftAlert(deps, cid, report)
	if report.Verdict == "regression" && deps.Log != nil {
		deps.Log("db", "warn", fmt.Sprintf("Plan drift regression on %s: %s", c.Label, report.Summary))
	}
	return report, nil
}

// SaveDBPlanDriftSnapshotFile exports the active baseline snapshot for connID to filePath atomically.
func (api *DBAPI) SaveDBPlanDriftSnapshotFile(connID, filePath string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cid := strings.TrimSpace(connID)
	ds := api.m.driftStore(deps)
	ds.mu.Lock()
	snap, ok := ds.baselines[cid]
	ds.mu.Unlock()
	if !ok || snap.ID == "" {
		return "", fmt.Errorf("no baseline plan drift snapshot recorded for connection %q", cid)
	}
	rawPath := strings.TrimSpace(filePath)
	if rawPath == "" || strings.ContainsAny(rawPath, "\x00\r\n") || strings.HasPrefix(rawPath, `\\`) || strings.HasPrefix(rawPath, `//`) {
		return "", fmt.Errorf("invalid snapshot path")
	}
	for _, seg := range strings.FieldsFunc(rawPath, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("snapshot path must not traverse parent directories")
		}
	}
	if err := db.SavePlanDriftSnapshotFile(rawPath, snap); err != nil {
		return "", err
	}
	rawAbs, err := filepath.Abs(rawPath)
	if err != nil {
		return "", err
	}
	if deps.Log != nil {
		deps.Log("db", "ok", fmt.Sprintf("Exported plan drift baseline to %s", rawAbs))
	}
	return rawAbs, nil
}

// LoadDBPlanDriftSnapshotFile imports a baseline snapshot JSON file and sets it active for connID.
func (api *DBAPI) LoadDBPlanDriftSnapshotFile(connID, filePath string) (db.PlanDriftSnapshot, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	cid := strings.TrimSpace(connID)
	if cid == "" {
		return db.PlanDriftSnapshot{}, fmt.Errorf("connection id is required")
	}
	snap, err := db.LoadPlanDriftSnapshotFile(filePath)
	if err != nil {
		return db.PlanDriftSnapshot{}, err
	}
	if snap.ID == "" {
		return db.PlanDriftSnapshot{}, fmt.Errorf("invalid plan drift snapshot: missing id")
	}
	ds := api.m.driftStore(deps)
	ds.mu.Lock()
	ds.baselines[cid] = snap
	ds.mu.Unlock()
	persistPlanDriftBaseline(deps, cid, snap)
	if deps.Log != nil {
		deps.Log("db", "ok", fmt.Sprintf("Loaded plan drift baseline %s (%d objects)", snap.ID, len(snap.Objects)))
	}
	return snap, nil
}

// ListDBPlanDriftAlerts returns recent SQLite schema/EXPLAIN plan drift reports (newest first).
func (api *DBAPI) ListDBPlanDriftAlerts() []db.PlanDriftReport {
	_, deps, err := api.m.state()
	if err != nil {
		return []db.PlanDriftReport{}
	}
	ds := api.m.driftStore(deps)
	ds.mu.Lock()
	defer ds.mu.Unlock()
	out := make([]db.PlanDriftReport, 0, len(ds.alerts))
	for i := len(ds.alerts) - 1; i >= 0; i-- {
		out = append(out, ds.alerts[i])
	}
	return out
}
