import assert from 'node:assert/strict';
import test from 'node:test';
import { flattenPrefixTree, formatLuaOutput, parsePipelineCommands, splitLuaList } from './redisV2Helpers.ts';
import { MAX_VIRTUAL_ROWS, computeVirtualWindow } from './redisVirtualWindow.ts';

test('splitLuaList splits commas and newlines while dropping blanks', () => {
  assert.deepEqual(splitLuaList('key1, key2\r\n  key3 ,,\n'), ['key1', 'key2', 'key3']);
  assert.deepEqual(splitLuaList('   \n , '), []);
});

test('formatLuaOutput formats nullish, strings, objects, and circular values', () => {
  assert.equal(formatLuaOutput(null), '(nil)');
  assert.equal(formatLuaOutput(undefined), '(nil)');
  assert.equal(formatLuaOutput('OK'), 'OK');
  assert.equal(formatLuaOutput({ count: 2 }), '{\n  "count": 2\n}');
  const circular: Record<string, unknown> = {};
  circular.self = circular;
  assert.equal(formatLuaOutput(circular), '[object Object]');
});

test('parsePipelineCommands strips comments and blank lines', () => {
  const input = '# comment\nSET a 1\r\n\n  # indented comment\n  INCR a  \n';
  assert.deepEqual(parsePipelineCommands(input), ['SET a 1', 'INCR a']);
});

test('flattenPrefixTree respects expanded node paths and depth', () => {
  const tree = [
    {
      prefix: 'app',
      keyCount: 5,
      memoryBytes: 100,
      children: [
        { prefix: 'cache', keyCount: 3, memoryBytes: 60, children: [] },
        { prefix: 'session', keyCount: 2, memoryBytes: 40, children: [] },
      ],
    },
    { prefix: 'jobs', keyCount: 1, memoryBytes: 20, children: [] },
  ];
  const collapsed = flattenPrefixTree(tree, new Set());
  assert.deepEqual(
    collapsed.map((r) => [r.path, r.depth, r.hasChildren]),
    [
      ['app', 0, true],
      ['jobs', 0, false],
    ],
  );
  const expanded = flattenPrefixTree(tree, new Set(['app']));
  assert.deepEqual(
    expanded.map((r) => [r.path, r.depth]),
    [
      ['app', 0],
      ['app/cache', 1],
      ['app/session', 1],
      ['jobs', 0],
    ],
  );
});

test('computeVirtualWindow handles empty and invalid dimensions', () => {
  assert.deepEqual(computeVirtualWindow(0, 0, 400, 24), { start: 0, end: 0, padTop: 0, padBottom: 0 });
  assert.deepEqual(computeVirtualWindow(100, 0, 400, 0), { start: 0, end: 0, padTop: 0, padBottom: 0 });
  assert.deepEqual(computeVirtualWindow(100, 0, 400, 24, 8, 0), { start: 0, end: 0, padTop: 0, padBottom: 0 });
});

test('computeVirtualWindow bounds DOM rows to MAX_VIRTUAL_ROWS on huge lists', () => {
  const win = computeVirtualWindow(50_000, 24_000, 6_000, 24, 8);
  assert.ok(win.end - win.start <= MAX_VIRTUAL_ROWS);
  assert.equal(win.padTop, win.start * 24);
  assert.equal(win.padBottom, (50_000 - win.end) * 24);
});

test('computeVirtualWindow clamps near start and bottom edges', () => {
  const top = computeVirtualWindow(200, -100, 240, 24, 4);
  assert.equal(top.start, 0);
  assert.equal(top.end, 18);
  assert.equal(top.padTop, 0);

  const bottom = computeVirtualWindow(200, 999_999, 240, 24, 4);
  assert.equal(bottom.end, 200);
  assert.equal(bottom.start, 182);
  assert.equal(bottom.padBottom, 0);
});

test('parsePipelineCommands returns empty array for comments-only script', () => {
  assert.deepEqual(parsePipelineCommands('# one\n  # two\n\n'), []);
});

test('flattenPrefixTree skips children when parent path is not expanded', () => {
  const tree = [
    {
      prefix: 'root',
      keyCount: 2,
      memoryBytes: 64,
      children: [
        {
          prefix: 'child',
          keyCount: 2,
          memoryBytes: 64,
          children: [{ prefix: 'leaf', keyCount: 2, memoryBytes: 64, children: [] }],
        },
      ],
    },
  ];
  assert.equal(flattenPrefixTree(tree, new Set(['other'])).length, 1);
  assert.equal(flattenPrefixTree(tree, new Set(['root'])).length, 2);
  assert.equal(flattenPrefixTree(tree, new Set(['root', 'root/child'])).length, 3);
});

test('computeVirtualWindow handles single-item and smaller-than-viewport lists', () => {
  assert.deepEqual(computeVirtualWindow(1, 0, 500, 24, 8), { start: 0, end: 1, padTop: 0, padBottom: 0 });
  assert.deepEqual(computeVirtualWindow(5, 0, 500, 24, 8), { start: 0, end: 5, padTop: 0, padBottom: 0 });
});
