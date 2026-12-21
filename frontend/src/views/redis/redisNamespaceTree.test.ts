import assert from 'node:assert/strict';
import test from 'node:test';
import { formatHexDump, formatStringDisplay } from './redisHelpers.ts';
import { buildNamespaceTree, flattenVisibleTree } from './redisNamespaceTree.ts';
import { computeVirtualWindow, MAX_VIRTUAL_ROWS } from './redisVirtualWindow.ts';

test('buildNamespaceTree groups colon-delimited keys and counts descendants', () => {
  const tree = buildNamespaceTree([
    { key: 'session:user:42', type: 'hash', ttlMs: 5000 },
    { key: 'session:user:7', type: 'hash', ttlMs: -1 },
    { key: 'session:meta', type: 'string', ttlMs: -1 },
    { key: 'plain', type: 'string', ttlMs: -1 },
  ]);

  assert.equal(tree.length, 2);
  assert.equal(tree[0].kind, 'folder');
  if (tree[0].kind === 'folder') {
    assert.equal(tree[0].label, 'session');
    assert.equal(tree[0].keyCount, 3);
    assert.deepEqual(tree[0].keys, ['session:user:42', 'session:user:7', 'session:meta']);
  }
  assert.equal(tree[1].kind, 'key');
  if (tree[1].kind === 'key') {
    assert.equal(tree[1].item.key, 'plain');
  }
});

test('flattenVisibleTree expands only opened folders', () => {
  const tree = buildNamespaceTree([
    { key: 'cache:a', type: 'string', ttlMs: -1 },
    { key: 'cache:b', type: 'string', ttlMs: -1 },
    { key: 'root', type: 'string', ttlMs: -1 },
  ]);

  const collapsed = flattenVisibleTree(tree, new Set());
  assert.equal(collapsed.length, 2);

  const expanded = flattenVisibleTree(tree, new Set(['f:cache']));
  assert.equal(expanded.length, 4);
  assert.equal(expanded[1].kind, 'key');
  assert.equal(expanded[2].kind, 'key');
});

test('computeVirtualWindow caps mounted rows at <= 80 even for huge lists and viewports', () => {
  const empty = computeVirtualWindow(0, 0, 500, 30);
  assert.deepEqual(empty, { start: 0, end: 0, padTop: 0, padBottom: 0 });

  const mid = computeVirtualWindow(10000, 30000, 600, 30, 8, MAX_VIRTUAL_ROWS);
  assert.ok(mid.end - mid.start <= 80, `mounted rows ${mid.end - mid.start} exceeded 80`);
  assert.equal(mid.padTop, mid.start * 30);
  assert.equal(mid.padBottom, (10000 - mid.end) * 30);

  const hugeViewport = computeVirtualWindow(5000, 1500, 10000, 30, 20, MAX_VIRTUAL_ROWS);
  assert.equal(hugeViewport.end - hugeViewport.start, 80);

  const nearEnd = computeVirtualWindow(500, 20000, 600, 30, 8, MAX_VIRTUAL_ROWS);
  assert.equal(nearEnd.end, 500);
  assert.equal(nearEnd.padBottom, 0);
  assert.ok(nearEnd.end - nearEnd.start <= 80);
});

test('formatHexDump and formatStringDisplay handle JSON, Hex, and Raw modes', () => {
  const hex = formatHexDump('Hi!\n');
  assert.ok(hex.startsWith('00000000  48 69 21 0a'));
  assert.ok(hex.includes('|Hi!.'));

  const validJson = formatStringDisplay('{"a":1}', 'json');
  assert.equal(validJson.lang, 'json');
  assert.equal(validJson.invalidJson, false);
  assert.equal(validJson.text, '{\n  "a": 1\n}');

  const badJson = formatStringDisplay('not-json', 'json');
  assert.equal(badJson.lang, 'text');
  assert.equal(badJson.invalidJson, true);
  assert.equal(badJson.text, 'not-json');

  const raw = formatStringDisplay('{"a":1}', 'raw');
  assert.equal(raw.lang, 'text');
  assert.equal(raw.text, '{"a":1}');
});
