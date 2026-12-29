package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestV9PlanDriftCaptureCompareAndTraversalGuard(t *testing.T) {
	ctx := context.Background()
	handle, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = handle.Close() }()

	if _, err := handle.ExecContext(ctx, `
		CREATE TABLE items (id INTEGER PRIMARY KEY, sku TEXT NOT NULL);
		CREATE INDEX idx_items_sku ON items(sku);
	`); err != nil {
		t.Fatalf("seed schema: %v", err)
	}

	tracked := []PlanDriftQueryEntry{
		{Name: "by_sku", SQL: "SELECT id FROM items WHERE sku = 'abc'"},
	}
	base, err := CaptureSQLitePlanDriftSnapshot(ctx, handle, "base-1", "With index", tracked)
	if err != nil {
		t.Fatalf("CaptureSQLitePlanDriftSnapshot baseline: %v", err)
	}
	if len(base.Objects) < 2 || base.SchemaHash == "" {
		t.Fatalf("unexpected baseline snapshot: %+v", base)
	}

	// Drop the index to force a regression + schema drift.
	if _, err := handle.ExecContext(ctx, `DROP INDEX idx_items_sku`); err != nil {
		t.Fatalf("drop index: %v", err)
	}
	cand, err := CaptureSQLitePlanDriftSnapshot(ctx, handle, "cand-1", "Index dropped", tracked)
	if err != nil {
		t.Fatalf("CaptureSQLitePlanDriftSnapshot candidate: %v", err)
	}

	rep := ComparePlanDriftSnapshots(base, cand)
	if !rep.SchemaChanged || len(rep.RemovedObjects) != 1 {
		t.Fatalf("expected removed index drift, got %+v", rep)
	}
	if rep.Verdict != "regression" && rep.Verdict != "drift" {
		t.Fatalf("expected regression or drift verdict, got %q", rep.Verdict)
	}

	// Save + round-trip load.
	dir := t.TempDir()
	okPath := filepath.Join(dir, "snapshot.json")
	if err := SavePlanDriftSnapshotFile(okPath, base); err != nil {
		t.Fatalf("SavePlanDriftSnapshotFile: %v", err)
	}
	loaded, err := LoadPlanDriftSnapshotFile(okPath)
	if err != nil || loaded.SchemaHash != base.SchemaHash {
		t.Fatalf("LoadPlanDriftSnapshotFile mismatch: loaded=%+v err=%v", loaded, err)
	}

	// Reject traversal / control-char paths.
	if _, err := LoadPlanDriftSnapshotFile(filepath.Join(dir, "..", "escape.json")); err == nil {
		t.Fatal("expected traversal path rejected on LoadPlanDriftSnapshotFile")
	}
	if err := SavePlanDriftSnapshotFile(filepath.Join(dir, "bad\x00.json"), base); err == nil {
		t.Fatal("expected NUL path rejected on SavePlanDriftSnapshotFile")
	}
}
