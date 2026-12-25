export interface ExplainPlanNodeLike {
  id: string;
  parentId?: string;
  op: string;
  relation?: string;
  indexName?: string;
  detail?: string;
  estimatedCost?: number | null;
  estimatedRows?: number | null;
  actualRows?: number | null;
  actualTimeMs?: number | null;
  buffersHit?: number | null;
  buffersRead?: number | null;
  warning?: string;
  children?: ExplainPlanNodeLike[];
}

export interface ExplainPlanResultLike {
  engine: string;
  format: string;
  statement: string;
  rawPlan?: string;
  root?: ExplainPlanNodeLike[];
  flat?: ExplainPlanNodeLike[];
  totalCost?: number | null;
  totalTimeMs?: number | null;
  durationMs: number;
  analyzed: boolean;
  rolledBack?: boolean;
  warnings?: string[];
}

export interface FlatExplainNode {
  node: ExplainPlanNodeLike;
  depth: number;
  costPct: number;
  rowsPct: number;
  timePct: number;
  isSeqScan: boolean;
  isIndexScan: boolean;
  hasWarning: boolean;
  warningText: string;
}

export interface ExplainPlanSummary {
  totalSteps: number;
  maxCost: number;
  totalCost: number;
  totalTimeMs: number;
  maxRows: number;
  seqScanCount: number;
  warningCount: number;
  warnings: string[];
}

/** Returns true when the plan operator performs a full table / sequential scan. */
export function isSeqScanOp(op: string): boolean {
  const up = op.trim().toUpperCase();
  if (!up) return false;
  if (up.includes('SEQ SCAN') || up.includes('TABLE SCAN') || up.includes('FULL SCAN')) return true;
  if (up === 'ALL') return true;
  if (up === 'SCAN' || (up.startsWith('SCAN ') && !up.includes('INDEX') && !up.includes('COVERING'))) return true;
  if (up.includes('CLUSTERED INDEX SCAN')) return true;
  return false;
}

/** Returns true when the plan operator uses an index seek/search/lookup. */
export function isIndexOp(op: string): boolean {
  const up = op.trim().toUpperCase();
  if (!up || isSeqScanOp(up)) return false;
  return (
    up.includes('INDEX') ||
    up.includes('SEARCH') ||
    up === 'REF' ||
    up === 'EQ_REF' ||
    up === 'CONST' ||
    up === 'RANGE' ||
    up.includes('SEEK')
  );
}

function numericOrZero(val: number | null | undefined): number {
  return typeof val === 'number' && Number.isFinite(val) && val > 0 ? val : 0;
}

function nodeRowCount(node: ExplainPlanNodeLike): number {
  if (typeof node.actualRows === 'number' && Number.isFinite(node.actualRows) && node.actualRows >= 0) {
    return node.actualRows;
  }
  return numericOrZero(node.estimatedRows);
}

function clampPct(value: number, denom: number): number {
  if (denom <= 0 || value <= 0) return 0;
  return Math.max(2, Math.min(100, Math.round((value / denom) * 100)));
}

function collectOrderedNodes(
  root: ExplainPlanNodeLike[] | undefined,
  flat: ExplainPlanNodeLike[] | undefined,
): Array<{ node: ExplainPlanNodeLike; depth: number }> {
  const out: Array<{ node: ExplainPlanNodeLike; depth: number }> = [];
  const seen = new Set<string>();

  const hasNestedChildren = (nodes: ExplainPlanNodeLike[]) =>
    nodes.some((n) => Array.isArray(n.children) && n.children.length > 0);

  if (root && root.length > 0 && hasNestedChildren(root)) {
    const walk = (list: ExplainPlanNodeLike[], depth: number) => {
      for (const node of list) {
        if (seen.has(node.id)) continue;
        seen.add(node.id);
        out.push({ node, depth });
        if (Array.isArray(node.children) && node.children.length > 0) {
          walk(node.children, depth + 1);
        }
      }
    };
    walk(root, 0);
    for (const node of flat ?? []) {
      if (!seen.has(node.id)) {
        seen.add(node.id);
        out.push({ node, depth: 0 });
      }
    }
    return out;
  }

  const source = flat && flat.length > 0 ? flat : (root ?? []);
  if (source.length === 0) return out;

  const ids = new Set(source.map((n) => n.id));
  const byParent = new Map<string, ExplainPlanNodeLike[]>();
  for (const n of source) {
    const key = n.parentId && ids.has(n.parentId) && n.parentId !== n.id ? n.parentId : '';
    const bucket = byParent.get(key) ?? [];
    bucket.push(n);
    byParent.set(key, bucket);
  }

  const visit = (parentKey: string, depth: number) => {
    for (const ch of byParent.get(parentKey) ?? []) {
      if (seen.has(ch.id)) continue;
      seen.add(ch.id);
      out.push({ node: ch, depth });
      visit(ch.id, depth + 1);
    }
  };
  visit('', 0);
  for (const n of source) {
    if (!seen.has(n.id)) {
      seen.add(n.id);
      out.push({ node: n, depth: 0 });
    }
  }
  return out;
}

/**
 * Flattens an ExplainPlanResult (nested root tree or parentId-linked flat array)
 * and computes normalized cost/row/time bar percentages and sequential-scan warnings.
 */
export function flattenExplainPlan(plan: ExplainPlanResultLike | null | undefined): FlatExplainNode[] {
  if (!plan) return [];
  const ordered = collectOrderedNodes(plan.root, plan.flat);
  if (ordered.length === 0) return [];

  let maxCost = numericOrZero(plan.totalCost);
  let maxRows = 0;
  let maxTime = numericOrZero(plan.totalTimeMs);

  for (const item of ordered) {
    const c = numericOrZero(item.node.estimatedCost);
    const r = nodeRowCount(item.node);
    const t = numericOrZero(item.node.actualTimeMs);
    if (c > maxCost) maxCost = c;
    if (r > maxRows) maxRows = r;
    if (t > maxTime) maxTime = t;
  }

  return ordered.map(({ node, depth }) => {
    const seqScan = isSeqScanOp(node.op);
    const idxScan = isIndexOp(node.op);
    const explicitWarning = node.warning?.trim() ?? '';
    const warningText =
      explicitWarning || (seqScan ? `Sequential scan on ${node.relation || 'table'} — consider adding an index` : '');
    const costVal = numericOrZero(node.estimatedCost);
    const rowsVal = nodeRowCount(node);
    const timeVal = numericOrZero(node.actualTimeMs);

    return {
      node,
      depth,
      costPct: clampPct(costVal, maxCost),
      rowsPct: clampPct(rowsVal, maxRows),
      timePct: clampPct(timeVal, maxTime),
      isSeqScan: seqScan,
      isIndexScan: idxScan,
      hasWarning: Boolean(warningText),
      warningText,
    };
  });
}

/** Computes aggregate summary stats and deduplicated warnings for an ExplainPlanResult. */
export function summarizeExplainPlan(plan: ExplainPlanResultLike | null | undefined): ExplainPlanSummary {
  const rows = flattenExplainPlan(plan);
  if (!plan || rows.length === 0) {
    return {
      totalSteps: 0,
      maxCost: 0,
      totalCost: 0,
      totalTimeMs: 0,
      maxRows: 0,
      seqScanCount: 0,
      warningCount: 0,
      warnings: [],
    };
  }

  let maxCost = 0;
  let maxRows = 0;
  let maxTime = 0;
  let seqScanCount = 0;
  const warningSet = new Set<string>();

  for (const w of plan.warnings ?? []) {
    const trimmed = w.trim();
    if (trimmed) warningSet.add(trimmed);
  }

  for (const item of rows) {
    const c = numericOrZero(item.node.estimatedCost);
    const r = nodeRowCount(item.node);
    const t = numericOrZero(item.node.actualTimeMs);
    if (c > maxCost) maxCost = c;
    if (r > maxRows) maxRows = r;
    if (t > maxTime) maxTime = t;
    if (item.isSeqScan) seqScanCount++;
    if (item.hasWarning && item.warningText) warningSet.add(item.warningText);
  }

  const totalCost = numericOrZero(plan.totalCost) || maxCost;
  const totalTimeMs = numericOrZero(plan.totalTimeMs) || maxTime;

  return {
    totalSteps: rows.length,
    maxCost,
    totalCost,
    totalTimeMs,
    maxRows,
    seqScanCount,
    warningCount: warningSet.size,
    warnings: [...warningSet],
  };
}

/** Formats raw JSON plan text cleanly when parseable, leaving non-JSON text untouched. */
export function formatRawExplainPlan(raw: string | undefined): string {
  const trimmed = raw?.trim() ?? '';
  if (!trimmed) return '';
  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      return raw ?? '';
    }
  }
  return raw ?? '';
}
