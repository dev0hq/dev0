package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

// CaptureSQLitePlanDriftSnapshot acquires a pooled SQLite handle and captures a schema + EXPLAIN drift snapshot.
func (m *Manager) CaptureSQLitePlanDriftSnapshot(ctx context.Context, conn store.DBConnection, password, id, label string, trackedQueries []PlanDriftQueryEntry) (PlanDriftSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	handle, release, err := m.acquire(conn, password)
	if err != nil {
		return PlanDriftSnapshot{}, scrubErrSecret(err, password)
	}
	defer release()
	return CaptureSQLitePlanDriftSnapshot(ctx, handle, id, label, trackedQueries)
}

const (
	maxPlanDriftObjects = 1000
	maxPlanDriftQueries = 64
	maxPlanDriftBytes   = 8 << 20
)

// SchemaObjectFingerprint captures the normalized DDL signature of one SQLite schema object.
type SchemaObjectFingerprint struct {
	Type  string `json:"type"` // table | index | view | trigger
	Name  string `json:"name"`
	Table string `json:"table,omitempty"`
	SQL   string `json:"sql"`
	Hash  string `json:"hash"`
}

// PlanDriftQueryEntry stores one tracked query's captured EXPLAIN plan inside a drift snapshot.
type PlanDriftQueryEntry struct {
	Name string            `json:"name"`
	SQL  string            `json:"sql"`
	Plan ExplainPlanResult `json:"plan"`
}

// PlanDriftSnapshot captures a SQLite schema fingerprint and optional tracked EXPLAIN plans.
type PlanDriftSnapshot struct {
	ID         string                    `json:"id"`
	Label      string                    `json:"label,omitempty"`
	CapturedAt string                    `json:"capturedAt"`
	SchemaHash string                    `json:"schemaHash"`
	Objects    []SchemaObjectFingerprint `json:"objects"`
	Queries    []PlanDriftQueryEntry     `json:"queries,omitempty"`
}

// PlanDriftQueryAlert summarizes a regression or change detected for one tracked SQL query.
type PlanDriftQueryAlert struct {
	Name    string          `json:"name"`
	SQL     string          `json:"sql"`
	Verdict string          `json:"verdict"` // regression | improved | neutral
	Summary string          `json:"summary"`
	Diff    ExplainPlanDiff `json:"diff"`
}

// PlanDriftReport compares two PlanDriftSnapshots for schema drift and EXPLAIN plan regressions.
type PlanDriftReport struct {
	BaselineID       string                    `json:"baselineId"`
	CandidateID      string                    `json:"candidateId"`
	ComparedAt       string                    `json:"comparedAt"`
	SchemaChanged    bool                      `json:"schemaChanged"`
	AddedObjects     []SchemaObjectFingerprint `json:"addedObjects,omitempty"`
	RemovedObjects   []SchemaObjectFingerprint `json:"removedObjects,omitempty"`
	ModifiedObjects  []SchemaObjectFingerprint `json:"modifiedObjects,omitempty"`
	QueryAlerts      []PlanDriftQueryAlert     `json:"queryAlerts,omitempty"`
	RegressionAlerts []string                  `json:"regressionAlerts,omitempty"`
	Verdict          string                    `json:"verdict"` // regression | drift | clean
	Summary          string                    `json:"summary"`
}

func hashTextSHA256(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

// CaptureSQLitePlanDriftSnapshot inspects sqlite_master and runs EXPLAIN QUERY PLAN for tracked queries.
func CaptureSQLitePlanDriftSnapshot(ctx context.Context, handle *sql.DB, id, label string, trackedQueries []PlanDriftQueryEntry) (PlanDriftSnapshot, error) {
	if handle == nil {
		return PlanDriftSnapshot{}, fmt.Errorf("sqlite handle is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(trackedQueries) > maxPlanDriftQueries {
		return PlanDriftSnapshot{}, fmt.Errorf("tracked query count exceeds cap (%d)", maxPlanDriftQueries)
	}
	snap := PlanDriftSnapshot{
		ID:         strings.TrimSpace(id),
		Label:      strings.TrimSpace(label),
		CapturedAt: time.Now().UTC().Format(time.RFC3339),
		Objects:    make([]SchemaObjectFingerprint, 0),
	}
	if snap.ID == "" {
		snap.ID = fmt.Sprintf("drift-%d", time.Now().UnixMilli())
	}

	rows, err := handle.QueryContext(ctx, `
		SELECT type, name, tbl_name, COALESCE(sql, '')
		FROM sqlite_master
		WHERE name NOT LIKE 'sqlite_%' AND type IN ('table','index','view','trigger')
		ORDER BY type, name
		LIMIT ?`, maxPlanDriftObjects)
	if err != nil {
		return PlanDriftSnapshot{}, fmt.Errorf("read sqlite schema: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var hashInput strings.Builder
	for rows.Next() {
		var obj SchemaObjectFingerprint
		if err := rows.Scan(&obj.Type, &obj.Name, &obj.Table, &obj.SQL); err != nil {
			return PlanDriftSnapshot{}, err
		}
		normSQL := strings.Join(strings.Fields(obj.SQL), " ")
		obj.SQL = normSQL
		obj.Hash = hashTextSHA256(obj.Type + "|" + obj.Name + "|" + obj.Table + "|" + normSQL)
		hashInput.WriteString(obj.Hash)
		hashInput.WriteByte('\n')
		snap.Objects = append(snap.Objects, obj)
	}
	if err := rows.Err(); err != nil {
		return PlanDriftSnapshot{}, err
	}
	snap.SchemaHash = hashTextSHA256(hashInput.String())

	for _, q := range trackedQueries {
		sqlText := strings.TrimSpace(q.SQL)
		if sqlText == "" {
			continue
		}
		plan, perr := ExplainQueryPlan(ctx, handle, "sqlite", sqlText, false)
		if perr != nil {
			return PlanDriftSnapshot{}, fmt.Errorf("explain tracked query %q: %w", q.Name, perr)
		}
		name := strings.TrimSpace(q.Name)
		if name == "" {
			name = hashTextSHA256(sqlText)
		}
		snap.Queries = append(snap.Queries, PlanDriftQueryEntry{
			Name: name,
			SQL:  sqlText,
			Plan: plan,
		})
	}
	return snap, nil
}

// ComparePlanDriftSnapshots compares baseline and candidate snapshots for schema drift and query regressions.
func ComparePlanDriftSnapshots(baseline, candidate PlanDriftSnapshot) PlanDriftReport {
	report := PlanDriftReport{
		BaselineID:  baseline.ID,
		CandidateID: candidate.ID,
		ComparedAt:  time.Now().UTC().Format(time.RFC3339),
		Verdict:     "clean",
	}

	objKey := func(o SchemaObjectFingerprint) string { return o.Type + ":" + strings.ToLower(o.Name) }
	baseObjs := make(map[string]SchemaObjectFingerprint, len(baseline.Objects))
	for _, o := range baseline.Objects {
		baseObjs[objKey(o)] = o
	}
	candObjs := make(map[string]SchemaObjectFingerprint, len(candidate.Objects))
	for _, o := range candidate.Objects {
		candObjs[objKey(o)] = o
	}

	keys := make([]string, 0, len(baseObjs)+len(candObjs))
	seen := make(map[string]bool)
	for k := range baseObjs {
		keys = append(keys, k)
		seen[k] = true
	}
	for k := range candObjs {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	for _, k := range keys {
		bo, inBase := baseObjs[k]
		co, inCand := candObjs[k]
		switch {
		case !inBase && inCand:
			report.AddedObjects = append(report.AddedObjects, co)
		case inBase && !inCand:
			report.RemovedObjects = append(report.RemovedObjects, bo)
		case bo.Hash != co.Hash:
			report.ModifiedObjects = append(report.ModifiedObjects, co)
		}
	}
	report.SchemaChanged = len(report.AddedObjects) > 0 || len(report.RemovedObjects) > 0 || len(report.ModifiedObjects) > 0
	for _, obj := range report.RemovedObjects {
		if obj.Type == "index" {
			report.RegressionAlerts = append(report.RegressionAlerts, fmt.Sprintf("removed index %s on %s", obj.Name, obj.Table))
		}
	}

	baseQ := make(map[string]PlanDriftQueryEntry, len(baseline.Queries))
	for _, q := range baseline.Queries {
		baseQ[q.Name] = q
	}
	for _, cq := range candidate.Queries {
		bq, ok := baseQ[cq.Name]
		if !ok {
			continue
		}
		diff := DiffExplainPlans(bq.Plan, cq.Plan)
		alert := PlanDriftQueryAlert{
			Name:    cq.Name,
			SQL:     cq.SQL,
			Verdict: diff.Verdict,
			Summary: diff.Summary,
			Diff:    diff,
		}
		report.QueryAlerts = append(report.QueryAlerts, alert)
		if diff.Verdict == "regression" {
			report.RegressionAlerts = append(report.RegressionAlerts, fmt.Sprintf("query %s: %s", cq.Name, diff.Summary))
		}
	}

	switch {
	case len(report.RegressionAlerts) > 0:
		report.Verdict = "regression"
		report.Summary = fmt.Sprintf("%d drift/plan regression alert(s) detected", len(report.RegressionAlerts))
	case report.SchemaChanged:
		report.Verdict = "drift"
		report.Summary = fmt.Sprintf("Schema changed (+%d / -%d / ~%d objects), no plan regressions", len(report.AddedObjects), len(report.RemovedObjects), len(report.ModifiedObjects))
	default:
		report.Verdict = "clean"
		report.Summary = "No schema drift or EXPLAIN plan regressions"
	}
	return report
}

// SavePlanDriftSnapshotFile writes a snapshot JSON atomically via fsutil.WriteAtomicTemp (0600).
func SavePlanDriftSnapshotFile(path string, snap PlanDriftSnapshot) error {
	clean := strings.TrimSpace(path)
	if clean == "" || strings.HasPrefix(clean, `\\`) || strings.HasPrefix(clean, `//`) {
		return fmt.Errorf("invalid snapshot path")
	}
	for _, seg := range strings.FieldsFunc(clean, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return fmt.Errorf("snapshot path must not traverse parent directories")
		}
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > maxPlanDriftBytes {
		return fmt.Errorf("plan drift snapshot exceeds %d MiB cap", maxPlanDriftBytes>>20)
	}
	dir := filepath.Dir(clean)
	if fi, lerr := os.Lstat(clean); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("snapshot path must not be a symlink")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return fsutil.WriteAtomicTemp(dir, "plan-drift-*.tmp", clean, data, 0o600)
}

// LoadPlanDriftSnapshotFile reads a bounded plan drift snapshot JSON file.
func LoadPlanDriftSnapshotFile(path string) (PlanDriftSnapshot, error) {
	abs, _, err := validateAnalyticsFilePath(path)
	if err != nil {
		return PlanDriftSnapshot{}, err
	}
	raw, err := fsutil.ReadFileCapped(abs, maxPlanDriftBytes)
	if err != nil {
		return PlanDriftSnapshot{}, err
	}
	var snap PlanDriftSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return PlanDriftSnapshot{}, fmt.Errorf("parse plan drift snapshot: %w", err)
	}
	return snap, nil
}
