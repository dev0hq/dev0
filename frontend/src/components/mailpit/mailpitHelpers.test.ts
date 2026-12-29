import assert from 'node:assert/strict';
import test from 'node:test';
import {
  EMAIL_IFRAME_CSP,
  PAGE_SIZE,
  buildInboxMenuItems,
  buildMessageMenuItems,
  formatMailSize,
  formatMailTime,
} from './mailpitHelpers.ts';

test('EMAIL_IFRAME_CSP locks down scripts and remote origins', () => {
  assert.match(EMAIL_IFRAME_CSP, /default-src 'none'/);
  assert.match(EMAIL_IFRAME_CSP, /font-src 'none'/);
  assert.equal(PAGE_SIZE, 50);
});

test('formatMailSize formats bytes and KiB cleanly', () => {
  assert.equal(formatMailSize(0), '');
  assert.equal(formatMailSize(-5), '');
  assert.equal(formatMailSize(512), '512 B');
  assert.equal(formatMailSize(2048), '2.0 KiB');
});

test('formatMailTime returns empty string for blank or invalid timestamps', () => {
  assert.equal(formatMailTime(''), '');
  assert.equal(formatMailTime('not-a-date'), '');
  assert.notEqual(formatMailTime('2026-12-29T04:00:00Z'), '');
});

test('buildInboxMenuItems toggles labels and disabled flags', () => {
  const noop = () => {};
  const idle = buildInboxMenuItems({
    autoPoll: false,
    unreadCount: 0,
    totalCount: 0,
    onToggleAutoPoll: noop,
    onMarkAllRead: noop,
    onOpenWebUI: noop,
    onClearAll: noop,
  });
  assert.equal(idle.find((i) => i.id === 'auto-poll')?.label, 'Auto-refresh (4s)');
  assert.equal(idle.find((i) => i.id === 'mark-all')?.disabled, true);
  assert.equal(idle.find((i) => i.id === 'clear-all')?.disabled, true);

  const active = buildInboxMenuItems({
    autoPoll: true,
    unreadCount: 2,
    totalCount: 5,
    onToggleAutoPoll: noop,
    onMarkAllRead: noop,
    onOpenWebUI: noop,
    onClearAll: noop,
  });
  assert.equal(active.find((i) => i.id === 'auto-poll')?.label, 'Stop auto-refresh');
  assert.equal(active.find((i) => i.id === 'mark-all')?.disabled, false);
  assert.equal(active.find((i) => i.id === 'clear-all')?.disabled, false);
});

test('buildMessageMenuItems returns empty when no message is selected', () => {
  assert.deepEqual(
    buildMessageMenuItems({
      selected: null,
      selectedSummary: null,
      selectedRaw: '',
      viewMode: 'text',
      onToggleRead: () => {},
      onCopyField: () => {},
      onToggleHtml: () => {},
      onToggleRaw: () => {},
      onDelete: () => {},
    }),
    [],
  );
});

test('buildMessageMenuItems copies active view body and omits HTML toggle when absent', () => {
  let copied = '';
  const items = buildMessageMenuItems({
    selected: {
      id: 'm-1',
      from: 'a@test',
      to: ['b@test'],
      subject: 'Hi',
      text: 'plain body',
      html: '',
      created: '2026-12-29T04:00:00Z',
      attachments: [],
    },
    selectedSummary: {
      id: 'm-1',
      from: 'a@test',
      to: ['b@test'],
      subject: 'Hi',
      read: false,
      created: '2026-12-29T04:00:00Z',
      size: 100,
      attachments: 0,
    },
    selectedRaw: 'raw eml',
    viewMode: 'raw',
    onToggleRead: () => {},
    onCopyField: (v) => {
      copied = v;
    },
    onToggleHtml: () => {},
    onToggleRaw: () => {},
    onDelete: () => {},
  });
  assert.equal(
    items.some((i) => i.id === 'toggle-html'),
    false,
  );
  const copyBody = items.find((i) => i.id === 'copy-body');
  assert.ok(copyBody && 'onSelect' in copyBody && copyBody.onSelect);
  copyBody.onSelect();
  assert.equal(copied, 'raw eml');
});
