import assert from 'node:assert/strict';
import test from 'node:test';
import { formatAnalyticsCSV, formatAnalyticsJSON } from './fileAnalyticsExport.ts';

test('formatAnalyticsCSV neutralizes formula injection prefixes', () => {
  const csv = formatAnalyticsCSV({
    columns: ['a', 'b', 'c', 'd', 'e'],
    rows: [['=SUM(A1)', '+1+1', '-2+3', '@cmd', 'safe']],
    rowCount: 1,
    durationMs: 2,
    sources: [],
  });
  assert.equal(csv, "a,b,c,d,e\r\n'=SUM(A1),'+1+1,'-2+3,'@cmd,safe");
});

test('formatAnalyticsCSV quotes commas, quotes, and newlines per RFC 4180', () => {
  const csv = formatAnalyticsCSV({
    columns: ['note', 'num'],
    rows: [['hello, "world"\nline2', null]],
    rowCount: 1,
    durationMs: 1,
    sources: [],
  });
  assert.equal(csv, 'note,num\r\n"hello, ""world""\nline2",');
});

test('formatAnalyticsCSV stringifies object cells safely', () => {
  const csv = formatAnalyticsCSV({
    columns: ['meta'],
    rows: [[{ k: 'v' }]],
    rowCount: 1,
    durationMs: 1,
    sources: [],
  });
  assert.equal(csv, 'meta\r\n"{""k"":""v""}"');
});

test('formatAnalyticsJSON maps positional rows to keyed objects with null fill', () => {
  const out = JSON.parse(
    formatAnalyticsJSON({
      columns: ['id', 'label', 'extra'],
      rows: [[1, 'alpha']],
      rowCount: 1,
      durationMs: 3,
      sources: [],
    }),
  );
  assert.deepEqual(out, [{ id: 1, label: 'alpha', extra: null }]);
});

test('formatAnalyticsJSON handles empty result sets', () => {
  assert.equal(
    formatAnalyticsJSON({ columns: ['id'], rows: [], rowCount: 0, durationMs: 0, sources: [] }),
    '[]',
  );
});

test('formatAnalyticsCSV neutralizes leading tab and CR characters', () => {
  const csv = formatAnalyticsCSV({
    columns: ['x', 'y'],
    rows: [['\t=1', '\r=2']],
    rowCount: 1,
    durationMs: 0,
    sources: [],
  });
  assert.equal(csv, 'x,y\r\n\'\t=1,"\'\r=2"');
});
