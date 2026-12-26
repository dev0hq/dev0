package db

import (
	"strings"
	"testing"
)

func f64(v float64) *float64 { return &v }
func i64(v int64) *int64     { return &v }

func TestDiffExplainPlansRegressionAndImprovement(t *testing.T) {
	base := ExplainPlanResult{
		Engine:    "postgres",
		TotalCost: f64(10.0),
		Flat: []ExplainPlanNode{
			{ID: "1", Op: "Index Scan", Relation: "orders", IndexName: "idx_orders_user", EstimatedCost: f64(10), EstimatedRows: i64(25)},
		},
	}
	candReg := ExplainPlanResult{
		Engine:    "postgres",
		TotalCost: f64(420.0),
		Flat: []ExplainPlanNode{
			{ID: "1", Op: "Seq Scan", Relation: "orders", EstimatedCost: f64(420), EstimatedRows: i64(50000)},
		},
	}
	reg := DiffExplainPlans(base, candReg)
	if reg.Verdict != "regression" {
		t.Fatalf("expected regression verdict, got %q (%s)", reg.Verdict, reg.Summary)
	}
	if len(reg.AddedSeqScans) != 1 || reg.AddedSeqScans[0] != "orders" {
		t.Fatalf("expected added seq scan on orders, got %v", reg.AddedSeqScans)
	}
	if len(reg.RemovedIndexes) != 1 || reg.RemovedIndexes[0] != "idx_orders_user" {
		t.Fatalf("expected removed index idx_orders_user, got %v", reg.RemovedIndexes)
	}
	if reg.TotalRowsDelta != 49975 {
		t.Fatalf("expected rows delta 49975, got %d", reg.TotalRowsDelta)
	}

	imp := DiffExplainPlans(candReg, base)
	if imp.Verdict != "improved" {
		t.Fatalf("expected improved verdict, got %q (%s)", imp.Verdict, imp.Summary)
	}
	if len(imp.RemovedSeqScans) != 1 || len(imp.AddedIndexes) != 1 {
		t.Fatalf("expected removed seq scan and added index, got %+v", imp)
	}
	if !strings.Contains(imp.Summary, "improved") {
		t.Fatalf("unexpected summary: %q", imp.Summary)
	}

	// Nil cost/rows safety check.
	neutral := DiffExplainPlans(
		ExplainPlanResult{Root: []ExplainPlanNode{{ID: "1", Op: "SCAN", Relation: "items"}}},
		ExplainPlanResult{Root: []ExplainPlanNode{{ID: "1", Op: "SCAN", Relation: "items"}}},
	)
	if neutral.Verdict != "neutral" {
		t.Fatalf("expected neutral verdict, got %q", neutral.Verdict)
	}
}
