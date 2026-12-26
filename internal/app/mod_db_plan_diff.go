package app

import (
	"fmt"

	"github.com/dev0hq/dev0/internal/db"
)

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
