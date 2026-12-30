import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildLocalTraceTimeline,
  canJumpTraceSpan,
  makeTraceSpanJumpTarget,
  normalizeSpanKind,
  traceBarRect,
} from './requestTraceTimelineHelper.ts';

test('normalizeSpanKind allows known kinds and defaults unknown values to log', () => {
  for (const kind of ['http', 'sql', 'redis', 'log', 'mail']) {
    assert.equal(normalizeSpanKind(kind), kind);
  }
  assert.equal(normalizeSpanKind('grpc'), 'log');
  assert.equal(normalizeSpanKind(''), 'log');
});

test('buildLocalTraceTimeline builds root HTTP span and flags error status codes', () => {
  const ok = buildLocalTraceTimeline({
    summary: {
      id: 'r1',
      method: 'GET',
      host: 'api.test',
      url: 'https://api.test/ok',
      statusCode: 200,
      durationMs: 40,
      startedAtMs: 1000,
    },
  } as never);
  assert.equal(ok.totalMs, 40);
  assert.equal(ok.rows.length, 1);
  assert.equal(ok.rows[0].kind, 'http');
  assert.equal(ok.rows[0].isError, false);
  assert.equal(ok.rows[0].meta, '200 · 40 ms');

  const fail = buildLocalTraceTimeline({
    summary: {
      id: 'r2',
      method: 'POST',
      host: 'api.test',
      url: 'https://api.test/err',
      statusCode: 0,
      durationMs: 0,
      startedAtMs: 1000,
    },
  } as never);
  assert.equal(fail.totalMs, 1);
  assert.equal(fail.rows[0].isError, true);
  assert.equal(fail.rows[0].meta, 'ERR · 1 ms');
});

test('buildLocalTraceTimeline computes SQL span offsets, truncation, and errors', () => {
  const longQuery = `SELECT ${'col,'.repeat(20)}1 FROM users`;
  const timeline = buildLocalTraceTimeline({
    summary: { id: 'r1', method: 'GET', host: 'app.test', statusCode: 200, durationMs: 20, startedAtMs: 1000 },
    sqlQueries: [
      { id: 'q1', timestampMs: 1015, durationMs: 25, query: longQuery, connectionId: 'pg-1', error: 'timeout' },
      { id: 'q2', timestampMs: 900, durationMs: 5, query: 'SELECT 1' },
    ],
  } as never);

  assert.equal(timeline.totalMs, 40);
  const q1 = timeline.rows.find((r) => r.id === 'sql-q1');
  const q2 = timeline.rows.find((r) => r.id === 'sql-q2');
  assert.ok(q1 && q2);
  assert.equal(q1.offsetMs, 15);
  assert.equal(q1.isError, true);
  assert.equal(q1.connId, 'pg-1');
  assert.ok(q1.label.endsWith('…'));
  assert.equal(q2.offsetMs, 0);
  assert.equal(q2.isError, false);
});

test('buildLocalTraceTimeline computes Redis span metadata and error flag', () => {
  const timeline = buildLocalTraceTimeline({
    summary: { id: 'r1', method: 'GET', host: 'app.test', statusCode: 200, durationMs: 10, startedAtMs: 500 },
    redisCommands: [
      { id: 'c1', timestampMs: 505, durationMs: 12, command: 'GET session:abc', connectionId: 'rd-1', error: 'ERR' },
    ],
  } as never);

  assert.equal(timeline.totalMs, 17);
  const c1 = timeline.rows.find((r) => r.id === 'redis-c1');
  assert.ok(c1);
  assert.equal(c1.kind, 'redis');
  assert.equal(c1.offsetMs, 5);
  assert.equal(c1.connId, 'rd-1');
  assert.equal(c1.isError, true);
});

test('buildLocalTraceTimeline flags error/fatal log entries case-insensitively', () => {
  const timeline = buildLocalTraceTimeline({
    summary: { id: 'r1', method: 'GET', host: 'app.test', statusCode: 200, durationMs: 10, startedAtMs: 100 },
    logs: [
      { id: 'l1', tsUnixMilli: 120, level: 'ERROR', source: 'php', message: 'boom' },
      { id: 'l2', tsUnixMilli: 105, level: 'warn', source: 'nginx', message: 'slow' },
    ],
  } as never);

  assert.equal(timeline.totalMs, 20);
  assert.equal(timeline.rows.find((r) => r.id === 'log-l1')?.isError, true);
  assert.equal(timeline.rows.find((r) => r.id === 'log-l2')?.isError, false);
});

test('buildLocalTraceTimeline parses mail timestamps and falls back on missing subject or bad date', () => {
  const base = Date.parse('2026-01-01T00:00:00.000Z');
  const timeline = buildLocalTraceTimeline({
    summary: { id: 'r1', method: 'POST', host: 'app.test', statusCode: 200, durationMs: 10, startedAtMs: base },
    emails: [
      { id: 'm1', created: '2026-01-01T00:00:00.050Z', subject: 'Welcome' },
      { id: 'm2', created: 'not-a-date', subject: '' },
    ],
  } as never);

  assert.equal(timeline.totalMs, 50);
  const m1 = timeline.rows.find((r) => r.id === 'mail-m1');
  const m2 = timeline.rows.find((r) => r.id === 'mail-m2');
  assert.equal(m1?.offsetMs, 50);
  assert.equal(m1?.targetRef, 'm1');
  assert.equal(m2?.offsetMs, 0);
  assert.equal(m2?.label, '(no subject)');
});

test('buildLocalTraceTimeline sorts spans by offset, kind rank, and id', () => {
  const timeline = buildLocalTraceTimeline({
    summary: { id: 'h1', method: 'GET', host: 'a.test', statusCode: 200, durationMs: 10, startedAtMs: 100 },
    sqlQueries: [{ id: 's1', timestampMs: 100, durationMs: 2, query: 'SELECT 1' }],
    redisCommands: [{ id: 'rd1', timestampMs: 100, durationMs: 2, command: 'PING' }],
    logs: [{ id: 'l1', tsUnixMilli: 100, level: 'info', source: 'app', message: 'hi' }],
    emails: [{ id: 'm1', created: '', subject: 'subj' }],
  } as never);

  assert.deepEqual(
    timeline.rows.map((r) => r.kind),
    ['http', 'sql', 'redis', 'log', 'mail'],
  );
});

test('traceBarRect clamps x, minimum width, and right edge within 0..100%', () => {
  assert.deepEqual(traceBarRect(0, 50, 100), { x: 0, w: 50 });
  assert.deepEqual(traceBarRect(-20, 0, 100), { x: 0, w: 1.5 });
  assert.deepEqual(traceBarRect(99, 50, 100), { x: 98, w: 2 });
  assert.deepEqual(traceBarRect(500, 1, 100), { x: 98, w: 1.5 });
});

test('canJumpTraceSpan and makeTraceSpanJumpTarget support only sql and redis with target metadata', () => {
  const sqlRow = {
    id: 'sql-1',
    kind: 'sql' as const,
    label: 'SELECT 1',
    offsetMs: 0,
    durationMs: 2,
    meta: '2 ms',
    connId: 'pg-1',
    targetRef: 'SELECT 1',
  };
  const redisRow = {
    id: 'rd-1',
    kind: 'redis' as const,
    label: 'GET k',
    offsetMs: 0,
    durationMs: 1,
    meta: '1 ms',
    targetRef: 'GET k',
  };
  const emptySql = { ...sqlRow, connId: undefined, targetRef: undefined };
  const httpRow = { ...sqlRow, kind: 'http' as const };

  assert.equal(canJumpTraceSpan(sqlRow), true);
  assert.equal(canJumpTraceSpan(redisRow), true);
  assert.equal(canJumpTraceSpan(emptySql), false);
  assert.equal(canJumpTraceSpan(httpRow), false);

  assert.deepEqual(makeTraceSpanJumpTarget(sqlRow), {
    kind: 'sql',
    action: 'db-explain',
    connId: 'pg-1',
    targetRef: 'SELECT 1',
  });
  assert.deepEqual(makeTraceSpanJumpTarget(redisRow), {
    kind: 'redis',
    action: 'redis-inspect',
    connId: undefined,
    targetRef: 'GET k',
  });
});
