import assert from 'node:assert/strict';
import test from 'node:test';
import { buildNamespaceTree, flattenVisibleTree } from './redisNamespaceTree.ts';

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
