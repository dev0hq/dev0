import assert from 'node:assert/strict';
import test from 'node:test';
import { computeGridStats, computeRowSelectionStats, formatStatNum } from './dbGridStats.ts';

test('computeGridStats returns zeros and nulls for empty input', () => {
  assert.deepEqual(computeGridStats([]), {
    count: 0,
    numericCount: 0,
    nullCount: 0,
    distinctCount: 0,
    sum: 0,
    avg: null,
    min: null,
    max: null,
  });
});

test('computeGridStats handles numbers, numeric strings, nulls, and non-numeric values', () => {
  const stats = computeGridStats([10, '20.5', null, undefined, 'abc', '', '   ', true, 10, -5]);
  assert.equal(stats.count, 10);
  assert.equal(stats.numericCount, 4);
  assert.equal(stats.nullCount, 2);
  assert.equal(stats.distinctCount, 7);
  assert.equal(stats.sum, 35.5);
  assert.equal(stats.avg, 8.875);
  assert.equal(stats.min, -5);
  assert.equal(stats.max, 20.5);
});

test('computeGridStats handles non-numeric-only input safely', () => {
  const stats = computeGridStats(['alpha', 'beta', 'alpha', null]);
  assert.equal(stats.count, 4);
  assert.equal(stats.numericCount, 0);
  assert.equal(stats.nullCount, 1);
  assert.equal(stats.distinctCount, 2);
  assert.equal(stats.sum, 0);
  assert.equal(stats.avg, null);
  assert.equal(stats.min, null);
  assert.equal(stats.max, null);
});

test('computeGridStats rejects NaN and Infinity as numeric values', () => {
  const stats = computeGridStats([Number.NaN, Number.POSITIVE_INFINITY, '1e309', 42]);
  assert.equal(stats.numericCount, 1);
  assert.equal(stats.sum, 42);
  assert.equal(stats.min, 42);
  assert.equal(stats.max, 42);
});

test('computeRowSelectionStats supports single column and all cells modes', () => {
  const rows: unknown[][] = [
    [1, 'alice', 100],
    [2, 'bob', null],
    [3, 'alice', 250],
  ];
  const colStats = computeRowSelectionStats(rows, [0, 1, 2], 2);
  assert.equal(colStats.count, 3);
  assert.equal(colStats.numericCount, 2);
  assert.equal(colStats.nullCount, 1);
  assert.equal(colStats.sum, 350);
  assert.equal(colStats.avg, 175);

  const allStats = computeRowSelectionStats(rows, [0, 2, 99], null);
  assert.equal(allStats.count, 6);
  assert.equal(allStats.numericCount, 4);
  assert.equal(allStats.distinctCount, 5);
});

test('formatStatNum formats integers, decimals, and null cleanly', () => {
  assert.equal(formatStatNum(null), '—');
  assert.equal(formatStatNum(12), '12');
  assert.equal(formatStatNum(3.14159), '3.1416');
  assert.equal(formatStatNum(Number.NaN), '—');
});
