package db

import (
	"context"
	"database/sql"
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
