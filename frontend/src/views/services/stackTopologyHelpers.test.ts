import assert from 'node:assert/strict';
import test from 'node:test';
import {
  TOPOLOGY_FILTERS,
  buildColumns,
  buildConflictMap,
  formatShortTime,
  groupOfKind,
  kindLabel,
  nodeStatusTone,
} from './stackTopologyHelpers.ts';

test('TOPOLOGY_FILTERS includes all expected group ids', () => {
  assert.deepEqual(
    TOPOLOGY_FILTERS.map((f) => f.id),
    ['all', 'site', 'worktree', 'proxy', 'runtime', 'data'],
  );
});

test('groupOfKind and kindLabel classify every node kind', () => {
  assert.equal(groupOfKind('site'), 'site');
  assert.equal(groupOfKind('worktree'), 'worktree');
  assert.equal(groupOfKind('proxy'), 'proxy');
  assert.equal(groupOfKind('php_pool'), 'runtime');
  assert.equal(groupOfKind('service'), 'runtime');
  assert.equal(groupOfKind('db'), 'data');
  assert.equal(groupOfKind('redis'), 'data');
  assert.equal(groupOfKind('tunnel'), 'data');

  assert.equal(kindLabel('worktree'), 'Worktree');
  assert.equal(kindLabel('php_pool'), 'PHP pool');
  assert.equal(kindLabel('db'), 'Database');
  assert.equal(kindLabel('redis'), 'Redis');
  assert.equal(kindLabel('tunnel'), 'SSH tunnel');
  assert.equal(kindLabel('proxy'), 'Proxy');
});

test('buildConflictMap lets error severity win over warn', () => {
  const map = buildConflictMap([
    { id: 'c1', kind: 'port', severity: 'warn', message: 'warn', nodes: ['n1', 'n2'] },
    { id: 'c2', kind: 'port', severity: 'error', message: 'err', nodes: ['n2'] },
    { id: 'c3', kind: 'port', severity: 'warn', message: 'warn2', nodes: ['n2', 'n3'] },
  ] as never);
  assert.equal(map.get('n1'), 'warn');
  assert.equal(map.get('n2'), 'error');
  assert.equal(map.get('n3'), 'warn');
});

test('nodeStatusTone prioritizes errors, then running, then warnings', () => {
  const map = new Map<string, 'warn' | 'error'>([
    ['err-node', 'error'],
    ['warn-node', 'warn'],
  ]);
  assert.equal(nodeStatusTone('running', 'err-node', map), 'err');
  assert.equal(nodeStatusTone('conflict', 'other', map), 'err');
  assert.equal(nodeStatusTone('error', 'other', map), 'err');
  assert.equal(nodeStatusTone('running', 'warn-node', map), 'ok');
  assert.equal(nodeStatusTone('tls', 'other', map), 'ok');
  assert.equal(nodeStatusTone('active', 'other', map), 'ok');
  assert.equal(nodeStatusTone('stopped', 'warn-node', map), 'warn');
  assert.equal(nodeStatusTone('missing', 'other', map), 'warn');
  assert.equal(nodeStatusTone('stopped', 'other', map), 'off');
});

test('buildColumns partitions nodes into 4 ordered columns', () => {
  const nodes = [
    { id: 's1', kind: 'site', label: 'app.test', status: 'running' },
    { id: 'w1', kind: 'worktree', label: 'wt.test', status: 'running' },
    { id: 'p1', kind: 'proxy', label: 'native', status: 'tls' },
    { id: 'php', kind: 'php_pool', label: '8.4', status: 'running' },
    { id: 'svc', kind: 'service', label: 'nginx', status: 'stopped' },
    { id: 'db', kind: 'db', label: 'pg', status: 'running' },
    { id: 'rd', kind: 'redis', label: 'redis', status: 'running' },
    { id: 'tn', kind: 'tunnel', label: 'ssh', status: 'active' },
  ];
  const cols = buildColumns(nodes as never);
  assert.equal(cols.length, 4);
  assert.deepEqual(
    cols.map((c) => c.nodes.map((n) => n.id)),
    [['s1', 'w1'], ['p1'], ['php', 'svc'], ['db', 'rd', 'tn']],
  );
});

test('formatShortTime handles missing and invalid timestamps', () => {
  assert.equal(formatShortTime(undefined), '');
  assert.equal(formatShortTime(''), '');
  assert.equal(formatShortTime('not-a-date'), '');
  assert.ok(formatShortTime('2026-01-15T12:30:45Z').length > 0);
});

test('buildConflictMap ignores empty nodes array safely', () => {
  const map = buildConflictMap([{ id: 'c0', kind: 'port', severity: 'error', message: 'empty', nodes: [] }] as never);
  assert.equal(map.size, 0);
});

test('groupOfKind maps unknown node kinds to data column group', () => {
  assert.equal(groupOfKind('custom-source'), 'data');
  assert.equal(kindLabel('custom'), 'Custom');
});

test('buildColumns returns empty node lists for empty input', () => {
  const cols = buildColumns([]);
  assert.equal(cols.length, 4);
  assert.ok(cols.every((c) => c.nodes.length === 0));
});
