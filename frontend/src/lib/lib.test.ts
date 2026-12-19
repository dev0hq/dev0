import assert from 'node:assert/strict';
import test from 'node:test';
import {
  collectCommands,
  collectModals,
  collectQuickActions,
  collectStatusItems,
  getKeepAliveIds,
  getVisibleModules,
  mergeModulesWithManifests,
  partitionRailModules,
  sortAndValidateModules,
} from './moduleRegistry.ts';
import type { ModuleSpec, ShellContext } from './moduleTypes.ts';
import { accentInkFor, contrastRatio, loadPref, savePref } from './ui.ts';
import { isPopoutModule, makeWindowInstanceTag, parseWindowLocation, shouldHandleWindowEvent } from './window.ts';

function fakeSpec(partial: Partial<ModuleSpec> & { id: string; order: number }): ModuleSpec {
  return {
    label: partial.id,
    description: `${partial.id} desc`,
    icon: partial.id,
    defaultEnabled: true,
    load: async () => ({ default: {} as never }),
    ...partial,
  };
}

test('sortAndValidateModules orders by order then id and rejects duplicates', () => {
  const sorted = sortAndValidateModules([
    fakeSpec({ id: 'zeta', order: 20 }),
    fakeSpec({ id: 'alpha', order: 20 }),
    fakeSpec({ id: 'first', order: 10 }),
  ]);
  assert.deepEqual(
    sorted.map((m) => m.id),
    ['first', 'alpha', 'zeta'],
  );
  assert.throws(() => sortAndValidateModules([fakeSpec({ id: 'dup', order: 1 }), fakeSpec({ id: 'dup', order: 2 })]));
});

test('mergeModulesWithManifests overlays backend truth and respects required/disabled filtering', () => {
  const specs = [
    fakeSpec({ id: 'ssh', order: 99, label: 'Old SSH' }),
    fakeSpec({ id: 'services', order: 10 }),
    fakeSpec({ id: 'settings', order: 999, pinnedBottom: true, required: true }),
  ];
  const merged = mergeModulesWithManifests(specs, [
    {
      id: 'ssh',
      label: 'SSH',
      description: 'SSH tools',
      icon: 'ssh',
      order: 20,
      defaultEnabled: true,
      keepAlive: true,
    },
  ]);
  assert.equal(merged.find((m) => m.id === 'ssh')?.label, 'SSH');
  assert.equal(getKeepAliveIds(merged).has('ssh'), true);

  const visible = getVisibleModules(merged, ['services']);
  assert.deepEqual(
    visible.map((m) => m.id),
    ['services', 'settings'],
  );
  const rail = partitionRailModules(visible);
  assert.deepEqual(
    rail.top.map((m) => m.id),
    ['services'],
  );
  assert.deepEqual(
    rail.bottom.map((m) => m.id),
    ['settings'],
  );

  // Opt-out disabledIds keeps newly added modules visible automatically.
  const withFuture = sortAndValidateModules([...merged, fakeSpec({ id: 'future', order: 50 })]);
  const optOutVisible = getVisibleModules(withFuture, ['services', 'settings'], ['ssh']);
  assert.deepEqual(
    optOutVisible.map((m) => m.id),
    ['services', 'future', 'settings'],
  );
});

test('collectors aggregate commands, status items, quick actions, and modals cleanly', () => {
  const specs = [
    fakeSpec({
      id: 'mod-a',
      order: 10,
      commands: () => [{ id: 'cmd-a', label: 'Run A', group: 'A', action: () => undefined }],
      statusItems: [{ id: 'st-a', order: 30, label: () => 'A: ok' }],
      quickActions: [{ id: 'qa-a', order: 20, label: 'A', onClick: () => undefined }],
      modals: [{ id: 'modal-a', load: async () => ({ default: {} as never }) }],
    }),
    fakeSpec({
      id: 'mod-b',
      order: 20,
      statusItems: [
        { id: 'st-b-hidden', order: 5, visible: () => false, label: () => 'hidden' },
        { id: 'st-b', order: 10, label: () => 'B: 1' },
      ],
      quickActions: [{ id: 'qa-b', order: 10, label: 'B', onClick: () => undefined }],
    }),
  ];
  const ctx = {} as ShellContext;
  assert.deepEqual(
    collectCommands(specs, ctx).map((c) => c.id),
    ['nav-mod-a', 'nav-mod-b', 'cmd-a'],
  );
  assert.deepEqual(
    collectStatusItems(specs, ctx).map((s) => s.id),
    ['st-b', 'st-a'],
  );
  assert.deepEqual(
    collectQuickActions(specs, ctx).map((q) => q.id),
    ['qa-b', 'qa-a'],
  );
  assert.deepEqual(
    collectModals(specs).map((m) => m.id),
    ['modal-a'],
  );
});

test('accentInkFor returns best WCAG contrast ink including mid-luminance colors', () => {
  assert.equal(accentInkFor('#e5a93b'), '#16130e');
  assert.equal(accentInkFor('#1e293b'), '#fcfbf8');
  assert.equal(accentInkFor('#4f9f7d'), '#16130e');
  assert.ok(contrastRatio('#4f9f7d', '#16130e') > contrastRatio('#4f9f7d', '#fcfbf8'));
});

test('loadPref and savePref degrade gracefully without localStorage', () => {
  assert.equal(loadPref('missing', 'fallback'), 'fallback');
  assert.doesNotThrow(() => savePref('missing', 'val'));
});

test('window helpers parse query params, scope events, and generate unique PTY tags', () => {
  assert.deepEqual(parseWindowLocation(''), {
    mode: 'main',
    moduleId: '',
    targetId: '',
    windowName: 'main',
  });
  assert.deepEqual(parseWindowLocation('?window=module&id=database&target=conn-1&win=module-database-conn-1'), {
    mode: 'module',
    moduleId: 'database',
    targetId: 'conn-1',
    windowName: 'module-database-conn-1',
  });
  assert.deepEqual(parseWindowLocation('?window=module&id=ssh&target=host-9'), {
    mode: 'module',
    moduleId: 'ssh',
    targetId: 'host-9',
    windowName: 'module-ssh-host-9',
  });
  assert.deepEqual(parseWindowLocation('?window=module&id=logs'), {
    mode: 'module',
    moduleId: 'logs',
    targetId: '',
    windowName: 'module-logs',
  });
  assert.equal(isPopoutModule('database'), true);
  assert.equal(isPopoutModule('settings'), false);

  assert.equal(shouldHandleWindowEvent('module-database-conn-1', 'module-database-conn-1'), true);
  assert.equal(shouldHandleWindowEvent('module-database-conn-1', 'main'), false);
  assert.equal(shouldHandleWindowEvent(undefined, 'main'), true);
  assert.equal(shouldHandleWindowEvent(undefined, 'module-ssh-host-1'), false);

  const tagA = makeWindowInstanceTag('ssh');
  const tagB = makeWindowInstanceTag('ssh');
  assert.notEqual(tagA, tagB);
  assert.match(tagA, /^ssh-[a-zA-Z0-9_-]+$/);
});
