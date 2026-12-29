import assert from 'node:assert/strict';
import test from 'node:test';
import { MAX_VIRTUAL_ROWS, computeVirtualWindow } from './redisVirtualWindow.ts';

test('computeVirtualWindow returns empty window for invalid or empty inputs', () => {
  assert.deepEqual(computeVirtualWindow(0, 0, 400, 28), { start: 0, end: 0, padTop: 0, padBottom: 0 });
  assert.deepEqual(computeVirtualWindow(100, 0, 400, 0), { start: 0, end: 0, padTop: 0, padBottom: 0 });
  assert.deepEqual(computeVirtualWindow(100, 0, 400, 28, 4, 0), { start: 0, end: 0, padTop: 0, padBottom: 0 });
});

test('computeVirtualWindow caps slice length at MAX_VIRTUAL_ROWS even on giant viewports', () => {
  const win = computeVirtualWindow(10000, 5000, 50000, 20, 10);
  assert.ok(win.end - win.start <= MAX_VIRTUAL_ROWS);
  assert.equal(win.end - win.start, MAX_VIRTUAL_ROWS);
});

test('computeVirtualWindow clamps negative scrollTop to start=0', () => {
  const win = computeVirtualWindow(200, -500, 280, 28, 4);
  assert.equal(win.start, 0);
  assert.equal(win.padTop, 0);
  assert.ok(win.padBottom > 0);
});

test('computeVirtualWindow clamps window cleanly at the end of the list', () => {
  const win = computeVirtualWindow(50, 99999, 280, 28, 2);
  assert.equal(win.end, 50);
  assert.equal(win.padBottom, 0);
  assert.equal(win.padTop, win.start * 28);
});

test('computeVirtualWindow handles small lists without exceeding totalCount', () => {
  const win = computeVirtualWindow(5, 0, 400, 28, 8);
  assert.deepEqual(win, { start: 0, end: 5, padTop: 0, padBottom: 0 });
});

test('computeVirtualWindow falls back to default viewport when viewportHeight is 0', () => {
  const win = computeVirtualWindow(500, 0, 0, 20, 2);
  assert.equal(win.start, 0);
  assert.equal(win.end, 18); // 14 default rows + 2*2 overscan
});
