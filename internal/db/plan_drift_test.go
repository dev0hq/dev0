package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPlanDriftSnapshotAndRegressionAlert(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "drift.sqlite")
	handle, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = handle.Close() }()

	if _, err := handle.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT); CREATE INDEX idx_users_email ON users(email);`); err != nil {
		t.Fatal(err)
	}
	queries := []PlanDriftQueryEntry{{Name: "by_email", SQL: "SELECT id FROM users WHERE email = 'a@b.test'"}}
	base, err := CaptureSQLitePlanDriftSnapshot(context.Background(), handle, "base-1", "before", queries)
	if err != nil {
		t.Fatalf("capture baseline: %v", err)
	}
	if base.SchemaHash == "" || len(base.Objects) != 2 || len(base.Queries) != 1 {
		t.Fatalf("unexpected baseline snapshot: %+v", base)
	}

	// Clean comparison against itself.
	clean := ComparePlanDriftSnapshots(base, base)
	if clean.Verdict != "clean" || clean.SchemaChanged {
		t.Fatalf("expected clean report, got %+v", clean)
	}

	// Drop index -> should trigger regression alert (removed index + scan regression).
	if _, err := handle.Exec(`DROP INDEX idx_users_email;`); err != nil {
		t.Fatal(err)
	}
	cand, err := CaptureSQLitePlanDriftSnapshot(context.Background(), handle, "cand-1", "after", queries)
	if err != nil {
		t.Fatalf("capture candidate: %v", err)
	}
	rep := ComparePlanDriftSnapshots(base, cand)
	if rep.Verdict != "regression" || !rep.SchemaChanged || len(rep.RemovedObjects) != 1 || len(rep.RegressionAlerts) == 0 {
		t.Fatalf("expected regression report, got %+v", rep)
	}

	// Round-trip save/load atomically.
	snapPath := filepath.Join(t.TempDir(), "snap.json")
	if err := SavePlanDriftSnapshotFile(snapPath, cand); err != nil {
		t.Fatalf("SavePlanDriftSnapshotFile: %v", err)
	}
	loaded, err := LoadPlanDriftSnapshotFile(snapPath)
	if err != nil {
		t.Fatalf("LoadPlanDriftSnapshotFile: %v", err)
	}
	if loaded.SchemaHash != cand.SchemaHash {
		t.Fatalf("schema hash mismatch: %s vs %s", loaded.SchemaHash, cand.SchemaHash)
	}
}

func TestPlanDriftMultiEngineNormalizationAndSeverity(t *testing.T) {
	// 1. PostgreSQL: Index Scan -> Seq Scan (high cost jump -> critical)
	pgBaseRaw := `[{"Plan":{"Node Type":"Index Scan","Relation Name":"orders","Index Name":"idx_orders_user","Total Cost":12.5,"Plan Rows":10}}]`
	pgCandRaw := `[{"Plan":{"Node Type":"Seq Scan","Relation Name":"orders","Total Cost":5200.0,"Plan Rows":100000}}]`
	pgBase, err := NormalizeExplainPlanForDrift("postgres", "SELECT * FROM orders WHERE user_id=1", pgBaseRaw)
	if err != nil {
		t.Fatalf("pg base normalize: %v", err)
	}
	pgCand, err := NormalizeExplainPlanForDrift("postgres", "SELECT * FROM orders WHERE user_id=1", pgCandRaw)
	if err != nil {
		t.Fatalf("pg cand normalize: %v", err)
	}
	pgRep := ComparePlanDriftSnapshots(
		PlanDriftSnapshot{ID: "pg-1", Engine: "postgres", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: pgBase}}},
		PlanDriftSnapshot{ID: "pg-2", Engine: "postgres", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: pgCand}}},
	)
	if pgRep.Verdict != "regression" || pgRep.Severity != "critical" || pgRep.Engine != "postgres" {
		t.Fatalf("expected critical pg regression, got %+v", pgRep)
	}

	// 2. MySQL / MariaDB: ref -> ALL
	myBaseRaw := `{"query_block":{"cost_info":{"query_cost":"4.0"},"table":{"table_name":"users","access_type":"ref","key":"idx_email","rows_examined_per_scan":1}}}`
	myCandRaw := `{"query_block":{"cost_info":{"query_cost":"90.0"},"table":{"table_name":"users","access_type":"ALL","rows_examined_per_scan":5000}}}`
	myBase, err := NormalizeExplainPlanForDrift("mysql", "SELECT * FROM users WHERE email='x'", myBaseRaw)
	if err != nil {
		t.Fatalf("mysql base normalize: %v", err)
	}
	myCand, err := NormalizeExplainPlanForDrift("mariadb", "SELECT * FROM users WHERE email='x'", myCandRaw)
	if err != nil {
		t.Fatalf("mariadb cand normalize: %v", err)
	}
	myRep := ComparePlanDriftSnapshots(
		PlanDriftSnapshot{ID: "my-1", Engine: "mysql", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: myBase}}},
		PlanDriftSnapshot{ID: "my-2", Engine: "mysql", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: myCand}}},
	)
	if myRep.Verdict != "regression" || myRep.Severity != "critical" {
		t.Fatalf("expected critical mysql regression, got %+v", myRep)
	}

	// 3. MSSQL ShowPlanXML: Index Seek -> Table Scan
	msBaseRaw := `<ShowPlanXML><BatchSequence><Batch><Statements><StmtSimple><QueryPlan><RelOp NodeId="0" PhysicalOp="Index Seek" LogicalOp="Index Seek" EstimateRows="2" EstimatedTotalSubtreeCost="0.01"><IndexScan><Object Table="[dbo].[Orders]" Index="[IX_Orders_User]"/></IndexScan></RelOp></QueryPlan></StmtSimple></Statements></Batch></BatchSequence></ShowPlanXML>`
	msCandRaw := `<ShowPlanXML><BatchSequence><Batch><Statements><StmtSimple><QueryPlan><RelOp NodeId="0" PhysicalOp="Table Scan" LogicalOp="Table Scan" EstimateRows="50000" EstimatedTotalSubtreeCost="4.5"><TableScan><Object Table="[dbo].[Orders]"/></TableScan></RelOp></QueryPlan></StmtSimple></Statements></Batch></BatchSequence></ShowPlanXML>`
	msBase, err := NormalizeExplainPlanForDrift("mssql", "SELECT * FROM dbo.Orders", msBaseRaw)
	if err != nil {
		t.Fatalf("mssql base normalize: %v", err)
	}
	msCand, err := NormalizeExplainPlanForDrift("mssql", "SELECT * FROM dbo.Orders", msCandRaw)
	if err != nil {
		t.Fatalf("mssql cand normalize: %v", err)
	}
	msRep := ComparePlanDriftSnapshots(
		PlanDriftSnapshot{ID: "ms-1", Engine: "mssql", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: msBase}}},
		PlanDriftSnapshot{ID: "ms-2", Engine: "mssql", Queries: []PlanDriftQueryEntry{{Name: "q1", Plan: msCand}}},
	)
	if msRep.Verdict != "regression" || msRep.Severity != "critical" {
		t.Fatalf("expected critical mssql regression, got %+v", msRep)
	}
}

func TestSavePlanDriftSnapshotFileRejectsTraversalAndSymlink(t *testing.T) {
	tmp := t.TempDir()
	snap := PlanDriftSnapshot{ID: "s1", Engine: "sqlite", SchemaHash: "abc"}
	for _, bad := range []string{
		filepath.Join(tmp, "sub") + "/../escape.json",
		`\\server\share\snap.json`,
		"bad\x00snap.json",
		"bad\nsnap.json",
	} {
		if err := SavePlanDriftSnapshotFile(bad, snap); err == nil {
			t.Fatalf("expected path %q to be rejected", bad)
		}
	}
	target := filepath.Join(tmp, "real.json")
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable in this environment: %v", err)
	}
	if err := SavePlanDriftSnapshotFile(link, snap); err == nil {
		t.Fatal("expected symlink target to be rejected")
	}
	dirLink := filepath.Join(tmp, "dirlink")
	realDir := filepath.Join(tmp, "realdir")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realDir, dirLink); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	if err := SavePlanDriftSnapshotFile(filepath.Join(dirLink, "snap.json"), snap); err == nil {
		t.Fatal("expected symlink ancestor directory to be rejected")
	}
}
