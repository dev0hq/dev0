import assert from 'node:assert/strict';
import test from 'node:test';
import {
  compileLogFilter,
  computeVirtualWindow,
  filterLogEntries,
  formatEntriesAsJSONL,
  formatSeverityFilter,
  isEditableEventTarget,
  parseSeverityFilter,
  resolveActiveLogBanner,
  toggleFieldPredicate,
} from './logsHelpers.ts';

test('computeVirtualWindow caps mounted rows to <= 80 for 2,500 entries', () => {
  const total = 2500;
  for (const scrollTop of [0, 600, 12000, 50000, 90000]) {
    const win = computeVirtualWindow(total, scrollTop, 720, 31, 12, 80);
    const mounted = win.endIdx - win.startIdx;
    assert.ok(mounted > 0 && mounted <= 80, `expected 1..80 mounted rows at scrollTop=${scrollTop}, got ${mounted}`);
    assert.ok(win.topSpacerPx >= 0);
    assert.ok(win.bottomSpacerPx >= 0);
  }
  const small = computeVirtualWindow(40, 0, 720, 31, 12, 80);
  assert.equal(small.startIdx, 0);
  assert.equal(small.endIdx, 40);
  assert.equal(small.topSpacerPx, 0);
  assert.equal(small.bottomSpacerPx, 0);
});

test('toggleFieldPredicate and filterLogEntries filter by JSON key=value chips', () => {
  let active: string[] = [];
  active = toggleFieldPredicate(active, 'status', '500');
  assert.deepEqual(active, ['status=500']);
  active = toggleFieldPredicate(active, 'method', 'POST');
  assert.deepEqual(active, ['status=500', 'method=POST']);
  active = toggleFieldPredicate(active, 'status', '500');
  assert.deepEqual(active, ['method=POST']);

  const entries = [
    {
      id: 1,
      ts: '12:00:00',
      source: 'nginx',
      level: 'err',
      message: 'request failed',
      raw: 'request failed',
      fields: { method: 'POST', status: '500' },
    },
    {
      id: 2,
      ts: '12:00:01',
      source: 'nginx',
      level: 'info',
      message: 'request ok',
      raw: 'request ok',
      fields: { method: 'GET', status: '200' },
    },
  ];
  const filter = compileLogFilter('', false);
  const rows = filterLogEntries(entries, 'buffer', 'all', 'all', false, filter, ['status=500', 'method=POST']);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].entry.id, 1);
});

test('resolveActiveLogBanner prioritizes regex/error banners over stream status', () => {
  const banner = resolveActiveLogBanner({
    mode: 'file',
    groupedMode: false,
    compiledFilter: compileLogFilter('[unclosed', true),
    tailErr: 'disk error',
    listErr: '',
    groupErr: '',
    presetErr: '',
    watchedFile: '/tmp/app.log',
  });
  assert.equal(banner?.tone, 'warn');
  assert.ok(banner?.text.includes('Invalid regex'));
});

test('parseSeverityFilter and formatSeverityFilter integrate Warn+ and Info+ without separate checkbox', () => {
  assert.deepEqual(parseSeverityFilter('warn+'), { level: 'warn', minLevelMode: true });
  assert.deepEqual(parseSeverityFilter('info+'), { level: 'info', minLevelMode: true });
  assert.deepEqual(parseSeverityFilter('err'), { level: 'err', minLevelMode: false });
  assert.equal(formatSeverityFilter('warn', true), 'warn+');
  assert.equal(formatSeverityFilter('info', true), 'info+');
  assert.equal(formatSeverityFilter('err', false), 'err');
  assert.equal(formatSeverityFilter('all', false), 'all');
});

test('formatEntriesAsJSONL serializes structured log entries line by line', () => {
  const jsonl = formatEntriesAsJSONL([
    {
      id: 1,
      ts: '2026-12-21T12:00:00Z',
      tsUnixMilli: 1766318400000,
      source: 'caddy.log',
      level: 'warn',
      message: 'GET /missing -> 404',
      raw: '{}',
      fields: { status: '404' },
    },
    {
      id: 2,
      ts: '2026-12-21T12:00:01Z',
      source: 'symfony.log',
      level: 'err',
      message: 'Auth failed',
      raw: 'Auth failed',
    },
  ]);
  const lines = jsonl.split('\n');
  assert.equal(lines.length, 2);
  const first = JSON.parse(lines[0]);
  assert.equal(first.source, 'caddy.log');
  assert.equal(first.fields.status, '404');
  const second = JSON.parse(lines[1]);
  assert.equal(second.level, 'err');
  assert.equal(second.fields, undefined);
});

test('isEditableEventTarget guards keyboard shortcuts inside text inputs', () => {
  assert.equal(isEditableEventTarget({ tagName: 'INPUT' } as unknown as EventTarget), true);
  assert.equal(isEditableEventTarget({ tagName: 'TEXTAREA' } as unknown as EventTarget), true);
  assert.equal(isEditableEventTarget({ tagName: 'DIV', isContentEditable: true } as unknown as EventTarget), true);
  assert.equal(isEditableEventTarget({ tagName: 'DIV' } as unknown as EventTarget), false);
  assert.equal(isEditableEventTarget(null), false);
});
