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

func TestDBAPIPlanDriftSQLitePersistenceAndFileRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "target.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY, code TEXT); CREATE INDEX idx_code ON orders(code);`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	metaDB, err := store.Open(filepath.Join(tmp, "meta.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = metaDB.Close() }()

	conn := store.DBConnection{ID: "sqlite-persist", Label: "Persist DB", Engine: "sqlite", FilePath: dbPath, Env: "local"}
	deps := Deps{
		DB:          metaDB,
		ResolveConn: func(string) (store.DBConnection, string, error) { return conn, "", nil },
	}

	m1 := NewDBModule()
	if err := m1.Init(deps); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m1.Close() }()
	queries := []db.PlanDriftQueryEntry{{Name: "by_code", SQL: "SELECT id FROM orders WHERE code = 'A'"}}
	snap, err := m1.api.CaptureDBPlanDriftSnapshot(conn.ID, "v1", queries, true)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	snapFile := filepath.Join(tmp, "baseline.json")
	if _, err := m1.api.SaveDBPlanDriftSnapshotFile(conn.ID, snapFile); err != nil {
		t.Fatalf("SaveDBPlanDriftSnapshotFile: %v", err)
	}
	h, err = sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`DROP INDEX idx_code;`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()
	if _, err := m1.api.RunDBPlanDriftCheck(conn.ID, nil); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := m1.Close(); err != nil {
		t.Fatal(err)
	}
	if _, ok := dbPlanDriftStores.Load(m1); ok {
		t.Fatal("expected dbPlanDriftStores entry to be evicted on Close()")
	}

	m2 := NewDBModule()
	if err := m2.Init(deps); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = m2.Close() }()
	base, err := m2.api.GetDBPlanDriftBaseline(conn.ID)
	if err != nil || base == nil || base.SchemaHash != snap.SchemaHash {
		t.Fatalf("expected persisted baseline %s, got base=%+v err=%v", snap.SchemaHash, base, err)
	}
	alerts := m2.api.ListDBPlanDriftAlerts()
	if len(alerts) != 1 || alerts[0].Verdict != "regression" {
		t.Fatalf("expected persisted regression alert, got %+v", alerts)
	}
	loaded, err := m2.api.LoadDBPlanDriftSnapshotFile("sqlite-other", snapFile)
	if err != nil || loaded.SchemaHash != snap.SchemaHash {
		t.Fatalf("LoadDBPlanDriftSnapshotFile: loaded=%+v err=%v", loaded, err)
	}
	// Traversal segments must be rejected before filepath.Abs cleans them.
	if _, err := m2.api.SaveDBPlanDriftSnapshotFile(conn.ID, filepath.Join(tmp, "sub")+"/../escape.json"); err == nil {
		t.Fatal("expected raw '..' traversal to be rejected")
	}
}
