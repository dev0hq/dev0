import assert from 'node:assert/strict';
import test from 'node:test';
import { buildSparklineSummary, formatSparklineTitle } from './topologySparkline.ts';

test('buildSparklineSummary handles empty and nullish inputs', () => {
  const empty = buildSparklineSummary([]);
  assert.equal(empty.points, '');
  assert.equal(empty.sampleCount, 0);
  assert.equal(empty.peakLatencyMs, 0);
  assert.equal(empty.avgLatencyMs, 0);
  assert.equal(empty.latestLatencyMs, 0);
  assert.equal(empty.totalErrors, 0);
  assert.equal(empty.hasErrors, false);
  assert.equal(empty.errorDots.length, 0);
  assert.equal(formatSparklineTitle(empty, 60), 'No samples in last 60s');

  const nullish = buildSparklineSummary(undefined);
  assert.equal(nullish.sampleCount, 0);
});

test('buildSparklineSummary handles single sample and draws horizontal line', () => {
  const res = buildSparklineSummary([{ ts: '2026-01-01T00:00:00Z', latencyMs: 42, errors: 2 }], {
    width: 84,
    height: 20,
    pad: 2,
  });
  assert.equal(res.sampleCount, 1);
  assert.equal(res.points, '2,10 82,10');
  assert.equal(res.peakLatencyMs, 42);
  assert.equal(res.avgLatencyMs, 42);
  assert.equal(res.latestLatencyMs, 42);
  assert.equal(res.totalErrors, 2);
  assert.equal(res.hasErrors, true);
  assert.equal(res.errorDots.length, 1);
  assert.equal(res.errorDots[0].x, 42);
  assert.equal(res.errorDots[0].y, 10);
});

test('buildSparklineSummary keeps flat baseline for all-zero latencies', () => {
  const res = buildSparklineSummary(
    [
      { ts: 't1', latencyMs: 0, errors: 0 },
      { ts: 't2', latencyMs: 0, errors: 0 },
      { ts: 't3', latencyMs: 0, errors: 0 },
    ],
    { width: 100, height: 24, pad: 2 },
  );
  assert.equal(res.points, '2,22 50,22 98,22');
  assert.equal(res.peakLatencyMs, 0);
  assert.equal(res.avgLatencyMs, 0);
  assert.equal(res.hasErrors, false);
});

test('buildSparklineSummary computes peak, avg, latest, and error dot coordinates', () => {
  const res = buildSparklineSummary(
    [
      { ts: 't1', latencyMs: 10, errors: 0 },
      { ts: 't2', latencyMs: 50, errors: 1 },
      { ts: 't3', latencyMs: 100, errors: 0 },
      { ts: 't4', latencyMs: 40, errors: 3 },
      { ts: 't5', latencyMs: 0, errors: 0 },
    ],
    { width: 84, height: 20, pad: 2 },
  );
  assert.equal(res.sampleCount, 5);
  assert.equal(res.peakLatencyMs, 100);
  assert.equal(res.avgLatencyMs, 40);
  assert.equal(res.latestLatencyMs, 0);
  assert.equal(res.totalErrors, 4);
  assert.equal(res.hasErrors, true);
  assert.equal(res.points, '2,16.4 22,10 42,2 62,11.6 82,18');
  assert.equal(res.errorDots.length, 2);
  assert.equal(res.errorDots[0].x, 22);
  assert.equal(res.errorDots[0].errors, 1);
  assert.equal(res.errorDots[1].x, 62);
  assert.equal(res.errorDots[1].errors, 3);
  assert.equal(formatSparklineTitle(res, 60), '60s: avg 40ms · peak 100ms · last 0ms · 4 err');
});

test('buildSparklineSummary clamps negative and non-finite samples', () => {
  const res = buildSparklineSummary(
    [
      { ts: 't1', latencyMs: -50, errors: -2 },
      { ts: 't2', latencyMs: Number.NaN, errors: 0 },
      { ts: 't3', latencyMs: 25, errors: 1 },
    ],
    { width: 60, height: 20, pad: 2 },
  );
  assert.equal(res.peakLatencyMs, 25);
  assert.equal(res.avgLatencyMs, 8);
  assert.equal(res.latestLatencyMs, 25);
  assert.equal(res.totalErrors, 1);
  assert.equal(res.errorDots.length, 1);
});
