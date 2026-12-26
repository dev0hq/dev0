package app

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
	_ "modernc.org/sqlite"
)

func TestDBAPIDiffExplainPlans(t *testing.T) {
	m := NewDBModule()
	if err := m.Init(Deps{}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	if _, err := m.api.DiffDBExplainPlans(db.ExplainPlanResult{}, db.ExplainPlanResult{}); err == nil {
		t.Fatal("expected error for empty explain plans")
	}
	c1, c2 := 5.0, 200.0
	res, err := m.api.DiffDBExplainPlans(
		db.ExplainPlanResult{Engine: "postgres", TotalCost: &c1, Flat: []db.ExplainPlanNode{{ID: "1", Op: "Index Scan", Relation: "users", IndexName: "idx_u"}}},
		db.ExplainPlanResult{Engine: "postgres", TotalCost: &c2, Flat: []db.ExplainPlanNode{{ID: "1", Op: "Seq Scan", Relation: "users"}}},
	)
	if err != nil {
		t.Fatalf("DiffDBExplainPlans: %v", err)
	}
	if res.Verdict != "regression" {
		t.Fatalf("expected regression verdict, got %+v", res)
	}
}

func TestDBAPIPlanDriftLifecycle(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "drift_api.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, sku TEXT); CREATE INDEX idx_sku ON items(sku);`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	conn := store.DBConnection{ID: "sqlite-drift", Label: "Drift DB", Engine: "sqlite", FilePath: dbPath, Env: "local"}
	m := NewDBModule()
	if err := m.Init(Deps{ResolveConn: func(string) (store.DBConnection, string, error) { return conn, "", nil }}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() {
		dbPlanDriftStores.Delete(m)
		_ = m.Close()
	}()

	queries := []db.PlanDriftQueryEntry{{Name: "by_sku", SQL: "SELECT id FROM items WHERE sku = 'X'"}}
	if _, err := m.api.CaptureDBPlanDriftSnapshot(conn.ID, "base", queries, true); err != nil {
		t.Fatalf("CaptureDBPlanDriftSnapshot: %v", err)
	}
	h, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`DROP INDEX idx_sku;`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	rep, err := m.api.RunDBPlanDriftCheck(conn.ID, nil)
	if err != nil {
		t.Fatalf("RunDBPlanDriftCheck: %v", err)
	}
	if rep.Verdict != "regression" {
		t.Fatalf("expected regression alert, got %+v", rep)
	}
	alerts := m.api.ListDBPlanDriftAlerts()
	if len(alerts) != 1 || alerts[0].Verdict != "regression" {
		t.Fatalf("unexpected drift alerts: %+v", alerts)
	}
}
