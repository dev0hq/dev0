import assert from 'node:assert/strict';
import test from 'node:test';
import {
  flattenExplainPlan,
  formatRawExplainPlan,
  isIndexOp,
  isSeqScanOp,
  summarizeExplainPlan,
  type ExplainPlanResultLike,
} from './explainPlanUtils.ts';

test('isSeqScanOp and isIndexOp classify multi-engine operators', () => {
  assert.equal(isSeqScanOp('Seq Scan'), true);
  assert.equal(isSeqScanOp('SCAN orders'), true);
  assert.equal(isSeqScanOp('ALL'), true);
  assert.equal(isSeqScanOp('Table Scan'), true);
  assert.equal(isSeqScanOp('Clustered Index Scan'), true);
  assert.equal(isSeqScanOp('SCAN CONSTANT ROW'), true);
  assert.equal(isSeqScanOp('SCAN orders USING COVERING INDEX idx_a'), false);
  assert.equal(isSeqScanOp('Index Scan'), false);

  assert.equal(isIndexOp('Index Scan'), true);
  assert.equal(isIndexOp('Index Only Scan'), true);
  assert.equal(isIndexOp('SEARCH users USING INTEGER PRIMARY KEY'), true);
  assert.equal(isIndexOp('eq_ref'), true);
  assert.equal(isIndexOp('Clustered Index Scan'), false);
  assert.equal(isIndexOp('Seq Scan'), false);
});

test('flattenExplainPlan walks nested children with cost/row percentages and seq-scan warnings', () => {
  const plan: ExplainPlanResultLike = {
    engine: 'postgres',
    format: 'json',
    statement: 'SELECT * FROM orders JOIN users ON users.id = orders.user_id',
    totalCost: 100,
    totalTimeMs: 25,
    durationMs: 28,
    analyzed: true,
    rolledBack: true,
    root: [
      {
        id: 'n1',
        op: 'Hash Join',
        estimatedCost: 100,
        estimatedRows: 500,
        actualRows: 400,
        actualTimeMs: 25,
        children: [
          {
            id: 'n2',
            parentId: 'n1',
            op: 'Seq Scan',
            relation: 'orders',
            estimatedCost: 50,
            estimatedRows: 1000,
            actualRows: 800,
            actualTimeMs: 12.5,
          },
          {
            id: 'n3',
            parentId: 'n1',
            op: 'Index Scan',
            relation: 'users',
            indexName: 'users_pkey',
            estimatedCost: 10,
            estimatedRows: 200,
            actualRows: 200,
            actualTimeMs: 5,
          },
        ],
      },
    ],
  };

  const rows = flattenExplainPlan(plan);
  assert.equal(rows.length, 3);
  assert.deepEqual(
    rows.map((r) => [r.node.id, r.depth, r.costPct, r.rowsPct, r.timePct, r.isSeqScan, r.isIndexScan]),
    [
      ['n1', 0, 100, 50, 100, false, false],
      ['n2', 1, 50, 100, 50, true, false],
      ['n3', 1, 10, 25, 20, false, true],
    ],
  );
  assert.match(rows[1].warningText, /orders/);
  assert.equal(rows[2].hasWarning, false);

  const summary = summarizeExplainPlan(plan);
  assert.equal(summary.totalSteps, 3);
  assert.equal(summary.totalCost, 100);
  assert.equal(summary.totalTimeMs, 25);
  assert.equal(summary.maxRows, 800);
  assert.equal(summary.seqScanCount, 1);
  assert.equal(summary.warningCount, 1);
});

test('flattenExplainPlan handles parentId-linked flat arrays and cycles safely', () => {
  const plan: ExplainPlanResultLike = {
    engine: 'sqlite',
    format: 'sqlite',
    statement: 'SELECT * FROM items',
    durationMs: 2,
    analyzed: false,
    flat: [
      { id: '1', op: 'Hash', parentId: '999', estimatedCost: 5, estimatedRows: 10 },
      {
        id: '2',
        op: 'SCAN items',
        parentId: '1',
        relation: 'items',
        estimatedCost: 2,
        estimatedRows: 50,
        warning: 'Full table scan',
      },
      { id: '3', op: 'Index Scan', parentId: '3', relation: 'tags', estimatedCost: 1, estimatedRows: 5 },
    ],
  };
  const rows = flattenExplainPlan(plan);
  assert.equal(rows.length, 3);
  assert.equal(rows[0].depth, 0);
  assert.equal(rows[1].node.id, '2');
  assert.equal(rows[1].depth, 1);
  assert.equal(rows[1].warningText, 'Full table scan');
  assert.equal(rows[2].node.id, '3');
  assert.equal(rows[2].depth, 0);
});

test('formatRawExplainPlan pretty-prints JSON and preserves plain text', () => {
  assert.equal(formatRawExplainPlan('{"a":1}'), '{\n  "a": 1\n}');
  assert.equal(formatRawExplainPlan('SCAN t USING INDEX idx'), 'SCAN t USING INDEX idx');
  assert.equal(formatRawExplainPlan('   '), '');
});

test('flattenExplainPlan handles empty/null plan gracefully', () => {
  assert.deepEqual(flattenExplainPlan(null), []);
  const s = summarizeExplainPlan(undefined);
  assert.equal(s.totalSteps, 0);
  assert.equal(s.seqScanCount, 0);
  assert.deepEqual(s.warnings, []);
});
