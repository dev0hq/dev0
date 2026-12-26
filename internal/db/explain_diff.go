package db

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

const maxPlanDiffNodes = 500

// ExplainPlanNodeDiff describes the change between matching baseline and candidate plan nodes.
type ExplainPlanNodeDiff struct {
	Key              string   `json:"key"`
	OpBaseline       string   `json:"opBaseline,omitempty"`
	OpCandidate      string   `json:"opCandidate,omitempty"`
	Relation         string   `json:"relation,omitempty"`
	IndexBaseline    string   `json:"indexBaseline,omitempty"`
	IndexCandidate   string   `json:"indexCandidate,omitempty"`
	CostDelta        *float64 `json:"costDelta,omitempty"`
	RowsDelta        *int64   `json:"rowsDelta,omitempty"`
	TimeDeltaMs      *float64 `json:"timeDeltaMs,omitempty"`
	SeqScanRegressed bool     `json:"seqScanRegressed,omitempty"`
	IndexAdded       bool     `json:"indexAdded,omitempty"`
	IndexRemoved     bool     `json:"indexRemoved,omitempty"`
	Change           string   `json:"change"` // added | removed | regressed | improved | unchanged
}

// ExplainPlanDiff summarizes performance and scan regressions between two EXPLAIN plans.
type ExplainPlanDiff struct {
	BaselineEngine    string                `json:"baselineEngine"`
	CandidateEngine   string                `json:"candidateEngine"`
	Verdict           string                `json:"verdict"` // regression | improved | neutral
	Summary           string                `json:"summary"`
	TotalCostDelta    *float64              `json:"totalCostDelta,omitempty"`
	TotalCostDeltaPct *float64              `json:"totalCostDeltaPct,omitempty"`
	TotalTimeDeltaMs  *float64              `json:"totalTimeDeltaMs,omitempty"`
	TotalRowsDelta    int64                 `json:"totalRowsDelta"`
	BaselineSeqScans  int                   `json:"baselineSeqScans"`
	CandidateSeqScans int                   `json:"candidateSeqScans"`
	AddedSeqScans     []string              `json:"addedSeqScans,omitempty"`
	RemovedSeqScans   []string              `json:"removedSeqScans,omitempty"`
	AddedIndexes      []string              `json:"addedIndexes,omitempty"`
	RemovedIndexes    []string              `json:"removedIndexes,omitempty"`
	NodeDiffs         []ExplainPlanNodeDiff `json:"nodeDiffs"`
	Truncated         bool                  `json:"truncated,omitempty"`
}

func isSeqScanOp(op string) bool {
	u := strings.ToUpper(strings.TrimSpace(op))
	return u == "SEQ SCAN" || u == "SCAN" || u == "ALL" || strings.Contains(u, "TABLE SCAN")
}

func flattenForDiff(plan ExplainPlanResult) []ExplainPlanNode {
	if len(plan.Flat) > 0 {
		return plan.Flat
	}
	var out []ExplainPlanNode
	var walk func(nodes []ExplainPlanNode)
	walk = func(nodes []ExplainPlanNode) {
		for _, n := range nodes {
			out = append(out, n)
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(plan.Root)
	return out
}

func diffNodeKey(n ExplainPlanNode, occ map[string]int) string {
	rel := strings.ToLower(strings.TrimSpace(n.Relation))
	if rel == "" {
		rel = strings.ToLower(strings.TrimSpace(n.Op))
	}
	if rel == "" {
		rel = n.ID
	}
	idx := occ[rel]
	occ[rel] = idx + 1
	return fmt.Sprintf("%s#%d", rel, idx)
}

func planRowTotal(nodes []ExplainPlanNode) int64 {
	var total int64
	for _, n := range nodes {
		if n.ActualRows != nil {
			total += *n.ActualRows
		} else if n.EstimatedRows != nil {
			total += *n.EstimatedRows
		}
	}
	return total
}

func planSeqScanRelations(nodes []ExplainPlanNode) map[string]int {
	out := make(map[string]int)
	for _, n := range nodes {
		if isSeqScanOp(n.Op) {
			name := strings.TrimSpace(n.Relation)
			if name == "" {
				name = n.Op
			}
			out[name]++
		}
	}
	return out
}

func planIndexSet(nodes []ExplainPlanNode) map[string]bool {
	out := make(map[string]bool)
	for _, n := range nodes {
		if idx := strings.TrimSpace(n.IndexName); idx != "" {
			out[idx] = true
		}
	}
	return out
}

// DiffExplainPlans compares a baseline and candidate ExplainPlanResult for cost, row,
// sequential-scan, and index-usage regressions.
func DiffExplainPlans(baseline, candidate ExplainPlanResult) ExplainPlanDiff {
	baseNodes := flattenForDiff(baseline)
	candNodes := flattenForDiff(candidate)

	diff := ExplainPlanDiff{
		BaselineEngine:  baseline.Engine,
		CandidateEngine: candidate.Engine,
		Verdict:         "neutral",
		NodeDiffs:       make([]ExplainPlanNodeDiff, 0),
	}

	if baseline.TotalCost != nil && candidate.TotalCost != nil {
		d := *candidate.TotalCost - *baseline.TotalCost
		diff.TotalCostDelta = &d
		if *baseline.TotalCost > 0 {
			pct := (d / *baseline.TotalCost) * 100
			diff.TotalCostDeltaPct = &pct
		}
	}
	if baseline.TotalTimeMs != nil && candidate.TotalTimeMs != nil {
		d := *candidate.TotalTimeMs - *baseline.TotalTimeMs
		diff.TotalTimeDeltaMs = &d
	}
	diff.TotalRowsDelta = planRowTotal(candNodes) - planRowTotal(baseNodes)

	baseSeq := planSeqScanRelations(baseNodes)
	candSeq := planSeqScanRelations(candNodes)
	for rel, cnt := range baseSeq {
		diff.BaselineSeqScans += cnt
		if candSeq[rel] < cnt {
			diff.RemovedSeqScans = append(diff.RemovedSeqScans, rel)
		}
	}
	for rel, cnt := range candSeq {
		diff.CandidateSeqScans += cnt
		if baseSeq[rel] < cnt {
			diff.AddedSeqScans = append(diff.AddedSeqScans, rel)
		}
	}
	sort.Strings(diff.AddedSeqScans)
	sort.Strings(diff.RemovedSeqScans)

	baseIdx := planIndexSet(baseNodes)
	candIdx := planIndexSet(candNodes)
	for idx := range candIdx {
		if !baseIdx[idx] {
			diff.AddedIndexes = append(diff.AddedIndexes, idx)
		}
	}
	for idx := range baseIdx {
		if !candIdx[idx] {
			diff.RemovedIndexes = append(diff.RemovedIndexes, idx)
		}
	}
	sort.Strings(diff.AddedIndexes)
	sort.Strings(diff.RemovedIndexes)

	baseOcc := make(map[string]int)
	baseMap := make(map[string]ExplainPlanNode, len(baseNodes))
	keysSet := make(map[string]bool, len(baseNodes)+len(candNodes))
	for _, n := range baseNodes {
		k := diffNodeKey(n, baseOcc)
		baseMap[k] = n
		keysSet[k] = true
	}
	candOcc := make(map[string]int)
	candMap := make(map[string]ExplainPlanNode, len(candNodes))
	for _, n := range candNodes {
		k := diffNodeKey(n, candOcc)
		candMap[k] = n
		keysSet[k] = true
	}
	keys := make([]string, 0, len(keysSet))
	for k := range keysSet {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	for i, k := range keys {
		if i >= maxPlanDiffNodes {
			diff.Truncated = true
			break
		}
		bn, hasBase := baseMap[k]
		cn, hasCand := candMap[k]
		nd := ExplainPlanNodeDiff{Key: k, Change: "unchanged"}
		switch {
		case hasBase && !hasCand:
			nd.OpBaseline = bn.Op
			nd.Relation = bn.Relation
			nd.IndexBaseline = bn.IndexName
			nd.Change = "removed"
		case !hasBase && hasCand:
			nd.OpCandidate = cn.Op
			nd.Relation = cn.Relation
			nd.IndexCandidate = cn.IndexName
			nd.SeqScanRegressed = isSeqScanOp(cn.Op)
			nd.IndexAdded = cn.IndexName != ""
			nd.Change = "added"
			if nd.SeqScanRegressed {
				nd.Change = "regressed"
			}
		default:
			nd.OpBaseline = bn.Op
			nd.OpCandidate = cn.Op
			nd.Relation = cn.Relation
			if nd.Relation == "" {
				nd.Relation = bn.Relation
			}
			nd.IndexBaseline = bn.IndexName
			nd.IndexCandidate = cn.IndexName
			if bn.EstimatedCost != nil && cn.EstimatedCost != nil {
				d := *cn.EstimatedCost - *bn.EstimatedCost
				nd.CostDelta = &d
			}
			if bn.EstimatedRows != nil && cn.EstimatedRows != nil {
				d := *cn.EstimatedRows - *bn.EstimatedRows
				nd.RowsDelta = &d
			}
			if bn.ActualTimeMs != nil && cn.ActualTimeMs != nil {
				d := *cn.ActualTimeMs - *bn.ActualTimeMs
				nd.TimeDeltaMs = &d
			}
			if !isSeqScanOp(bn.Op) && isSeqScanOp(cn.Op) {
				nd.SeqScanRegressed = true
			}
			if bn.IndexName == "" && cn.IndexName != "" {
				nd.IndexAdded = true
			}
			if bn.IndexName != "" && cn.IndexName == "" {
				nd.IndexRemoved = true
			}
			switch {
			case nd.SeqScanRegressed || nd.IndexRemoved || (nd.CostDelta != nil && *nd.CostDelta > math.Max(1, math.Abs(derefFloat(bn.EstimatedCost))*0.2)):
				nd.Change = "regressed"
			case (isSeqScanOp(bn.Op) && !isSeqScanOp(cn.Op)) || nd.IndexAdded || (nd.CostDelta != nil && *nd.CostDelta < -math.Max(1, math.Abs(derefFloat(bn.EstimatedCost))*0.2)):
				nd.Change = "improved"
			}
		}
		diff.NodeDiffs = append(diff.NodeDiffs, nd)
	}

	regressed := len(diff.AddedSeqScans) > 0 || len(diff.RemovedIndexes) > 0 || (diff.TotalCostDeltaPct != nil && *diff.TotalCostDeltaPct > 20)
	improved := len(diff.RemovedSeqScans) > 0 || len(diff.AddedIndexes) > 0 || (diff.TotalCostDeltaPct != nil && *diff.TotalCostDeltaPct < -20)
	var parts []string
	switch {
	case regressed && !improved:
		diff.Verdict = "regression"
		parts = append(parts, "Plan regression detected")
	case improved && !regressed:
		diff.Verdict = "improved"
		parts = append(parts, "Plan improved")
	case regressed && improved:
		diff.Verdict = "regression"
		parts = append(parts, "Mixed plan changes (regression signals present)")
	default:
		diff.Verdict = "neutral"
		parts = append(parts, "No significant plan regression")
	}
	if diff.TotalCostDelta != nil {
		if diff.TotalCostDeltaPct != nil {
			parts = append(parts, fmt.Sprintf("cost delta %+.1f (%+.1f%%)", *diff.TotalCostDelta, *diff.TotalCostDeltaPct))
		} else {
			parts = append(parts, fmt.Sprintf("cost delta %+.1f", *diff.TotalCostDelta))
		}
	}
	if len(diff.AddedSeqScans) > 0 {
		parts = append(parts, fmt.Sprintf("+%d seq scan(s): %s", len(diff.AddedSeqScans), strings.Join(diff.AddedSeqScans, ", ")))
	}
	if len(diff.RemovedIndexes) > 0 {
		parts = append(parts, fmt.Sprintf("removed index(es): %s", strings.Join(diff.RemovedIndexes, ", ")))
	}
	if len(diff.AddedIndexes) > 0 {
		parts = append(parts, fmt.Sprintf("added index(es): %s", strings.Join(diff.AddedIndexes, ", ")))
	}
	diff.Summary = strings.Join(parts, " · ")
	return diff
}

func derefFloat(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}
