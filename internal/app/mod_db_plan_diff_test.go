package app

import (
	"testing"

	"github.com/dev0hq/dev0/internal/db"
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
