import { Call } from '@wailsio/runtime';
import { invoke } from '../../lib/invoke';
import type { ExplainPlanResult } from '../../modules/database/api';

export interface ExplainPlanNodeDiff {
  key: string;
  opBaseline?: string;
  opCandidate?: string;
  relation?: string;
  indexBaseline?: string;
  indexCandidate?: string;
  costDelta?: number;
  rowsDelta?: number;
  timeDeltaMs?: number;
  seqScanRegressed?: boolean;
  indexAdded?: boolean;
  indexRemoved?: boolean;
  change: 'added' | 'removed' | 'regressed' | 'improved' | 'unchanged' | string;
}

export interface ExplainPlanDiff {
  baselineEngine: string;
  candidateEngine: string;
  verdict: 'regression' | 'improved' | 'neutral' | string;
  summary: string;
  totalCostDelta?: number;
  totalCostDeltaPct?: number;
  totalTimeDeltaMs?: number;
  totalRowsDelta: number;
  baselineSeqScans: number;
  candidateSeqScans: number;
  addedSeqScans?: string[];
  removedSeqScans?: string[];
  addedIndexes?: string[];
  removedIndexes?: string[];
  nodeDiffs: ExplainPlanNodeDiff[];
  truncated?: boolean;
}

export const dbPlanDiffApi = {
  diffExplainPlans(baseline: ExplainPlanResult, candidate: ExplainPlanResult): Promise<ExplainPlanDiff> {
    return invoke<ExplainPlanDiff>('DBAPI', 'DiffDBExplainPlans', () =>
      Call.ByName('github.com/dev0hq/dev0/internal/app.DBAPI.DiffDBExplainPlans', baseline, candidate),
    );
  },
};
