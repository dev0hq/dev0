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
