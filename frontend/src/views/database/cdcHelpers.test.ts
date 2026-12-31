import assert from 'node:assert/strict';
import test from 'node:test';
import { cdcModeLabel, cdcTransportLabel, formatCDCRow, mergeCDCEvents, opBadgeClass } from './cdcHelpers.ts';

test('mergeCDCEvents deduplicates by seq+id, orders newest first, and enforces cap', () => {
  const existing = [
    { id: 'e2', seq: 2, engine: 'sqlite', table: 't', op: 'update', capturedAtMs: 20, source: 'sqlite_trigger' },
    { id: 'e1', seq: 1, engine: 'sqlite', table: 't', op: 'insert', capturedAtMs: 10, source: 'sqlite_trigger' },
  ];
  const incoming = [
    { id: 'e2', seq: 2, engine: 'sqlite', table: 't', op: 'update', capturedAtMs: 20, source: 'sqlite_trigger' },
    { id: 'e3', seq: 3, engine: 'sqlite', table: 't', op: 'delete', capturedAtMs: 30, source: 'sqlite_trigger' },
  ];
  const merged = mergeCDCEvents(existing, incoming, 2);
  assert.deepEqual(
    merged.map((e) => e.seq),
    [3, 2],
  );
});

test('cdcTransportLabel and cdcModeLabel format daemon and fallback statuses', () => {
  const daemonSt = {
    sessionId: 's1',
    running: true,
    engine: 'sqlite',
    table: 'users',
    source: 'sqlite_trigger',
    mode: 'trigger',
    viaDaemon: true,
    lastVersion: 1,
    eventCount: 2,
    buffered: 2,
    droppedCount: 0,
  };
  assert.equal(cdcTransportLabel(daemonSt), 'daemon');
  assert.equal(cdcModeLabel(daemonSt), 'trigger');

  const localSt = { ...daemonSt, viaDaemon: false, mode: undefined, source: 'redis_stream' };
  assert.equal(cdcTransportLabel(localSt), 'in-process');
  assert.equal(cdcModeLabel(localSt), 'stream');
});

test('formatCDCRow truncates long JSON payloads and opBadgeClass maps ops', () => {
  assert.equal(formatCDCRow(undefined), '—');
  assert.ok(formatCDCRow({ big: 'x'.repeat(240) }).endsWith('…'));
  assert.equal(opBadgeClass('insert'), 'badge mono ok');
  assert.equal(opBadgeClass('delete'), 'badge mono err');
  assert.equal(opBadgeClass('update'), 'badge mono warn');
});
