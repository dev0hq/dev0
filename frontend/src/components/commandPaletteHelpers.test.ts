import assert from 'node:assert/strict';
import test from 'node:test';
import { KIND_ORDER, buildPaletteCommands, buildPaletteRows, filterPaletteCommands } from './commandPaletteHelpers.ts';

test('buildPaletteCommands prepends switch-workspace entry once in commands mode', () => {
  let entered = 0;
  const base = [{ id: 'open-logs', label: 'Open Logs', group: 'View', action: () => {} }];
  const built = buildPaletteCommands({
    pickerMode: 'commands',
    commands: base,
    wsSites: [],
    wsActiveDir: '',
    onEnterWorkspacePicker: () => entered++,
    onSwitchWorkspace: () => {},
  });
  assert.equal(built.length, 2);
  assert.equal(built[0].id, 'switch-workspace');
  built[0].action();
  assert.equal(entered, 1);

  const deduped = buildPaletteCommands({
    pickerMode: 'commands',
    commands: built,
    wsSites: [],
    wsActiveDir: '',
    onEnterWorkspacePicker: () => {},
    onSwitchWorkspace: () => {},
  });
  assert.equal(deduped.length, 2);
});

test('buildPaletteCommands builds workspace picker rows and marks active site', () => {
  const picked: string[] = [];
  const sites = [
    { name: 'shop', domain: 'shop.test', path: 'D:\\www\\shop', runtime: 'php' },
    { name: 'api', domain: 'api.test', path: 'D:\\www\\api', runtime: 'proxy' },
  ];
  const rows = buildPaletteCommands({
    pickerMode: 'workspaces',
    commands: [],
    wsSites: sites as never,
    wsActiveDir: 'd:\\www\\shop',
    onEnterWorkspacePicker: () => {},
    onSwitchWorkspace: (s) => picked.push(s.domain),
  });
  assert.equal(rows.length, 2);
  assert.equal(rows[0].label, 'shop.test (active)');
  assert.equal(rows[1].label, 'api.test');
  rows[1].action();
  assert.deepEqual(picked, ['api.test']);
});

test('filterPaletteCommands supports multi-token case-insensitive matching', () => {
  const cmds = [
    { id: '1', label: 'Restart Nginx', group: 'Services', keywords: ['web', 'proxy'], action: () => {} },
    { id: '2', label: 'Open Database', group: 'Navigation', keywords: ['sql', 'db'], action: () => {} },
  ];
  assert.equal(filterPaletteCommands(cmds, '').length, 2);
  assert.deepEqual(
    filterPaletteCommands(cmds, 'PROXY restart').map((c) => c.id),
    ['1'],
  );
  assert.equal(filterPaletteCommands(cmds, 'nginx sql').length, 0);
});

test('buildPaletteRows orders global search hits by KIND_ORDER then score', () => {
  const cmds = [{ id: 'c1', label: 'Cmd', group: 'G', action: () => {} }];
  const hits = [
    { kind: 'workspace', id: 'w1', title: 'WS', subtitle: '', score: 99 },
    { kind: 'site', id: 's1', title: 'Site Low', subtitle: '', score: 10 },
    { kind: 'site', id: 's2', title: 'Site High', subtitle: '', score: 50 },
    { kind: 'custom', id: 'x1', title: 'Custom', subtitle: '', score: 100 },
  ];
  assert.equal(buildPaletteRows(cmds, 'commands', 'a', hits as never).length, 1);
  assert.equal(buildPaletteRows(cmds, 'workspaces', 'site', hits as never).length, 1);

  const rows = buildPaletteRows(cmds, 'commands', 'si', hits as never);
  assert.deepEqual(
    rows.map((r) => r.key),
    ['cmd:c1', 'hit:site:s2', 'hit:site:s1', 'hit:workspace:w1', 'hit:custom:x1'],
  );
  assert.ok(KIND_ORDER.indexOf('site') < KIND_ORDER.indexOf('workspace'));
});

test('filterPaletteCommands handles whitespace-only query and missing keywords', () => {
  const cmds = [{ id: 'a', label: 'Reload', group: 'App', action: () => {} }];
  assert.equal(filterPaletteCommands(cmds, '   ').length, 1);
  assert.equal(filterPaletteCommands(cmds, 'app').length, 1);
});

test('buildPaletteRows falls back to default badge for unknown hit kinds', () => {
  const rows = buildPaletteRows([], 'commands', 'foo', [
    { kind: 'novel', id: 'n1', title: 'Novel', subtitle: '', score: 1 },
  ] as never);
  assert.equal(rows.length, 1);
  assert.equal(rows[0].kind, 'hit');
  if (rows[0].kind === 'hit') {
    assert.equal(rows[0].badge, 'novel');
    assert.equal(rows[0].group, 'Search · Results');
  }
});

test('buildPaletteCommands omits runtime shortcut when empty in workspace mode', () => {
  const rows = buildPaletteCommands({
    pickerMode: 'workspaces',
    commands: [],
    wsSites: [{ name: 'plain', domain: '', path: '/tmp/plain', runtime: '' }] as never,
    wsActiveDir: '',
    onEnterWorkspacePicker: () => {},
    onSwitchWorkspace: () => {},
  });
  assert.equal(rows[0].label, 'plain');
  assert.equal(rows[0].shortcut, undefined);
});
