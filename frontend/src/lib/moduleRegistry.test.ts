import assert from 'node:assert/strict';
import test from 'node:test';
import { RAIL_GROUPS, groupRailModules, mergeModulesWithManifests, partitionRailModules } from './moduleRegistry.ts';
import type { ModuleGroup, ModuleSpec } from './moduleTypes.ts';

function spec(
  id: string,
  order: number,
  extra: Partial<Pick<ModuleSpec, 'group' | 'groupOrder' | 'pinnedBottom' | 'defaultEnabled' | 'required'>> = {},
): ModuleSpec {
  return {
    id,
    label: id,
    description: `${id} desc`,
    icon: id,
    order,
    defaultEnabled: true,
    load: async () => ({ default: {} as never }),
    ...extra,
  };
}

test('RAIL_GROUPS defines the 4 canonical left-rail clusters in order', () => {
  assert.deepEqual(
    RAIL_GROUPS.map((g) => [g.id, g.label]),
    [
      ['stack', 'Local Stack'],
      ['data', 'Data & API'],
      ['remote', 'Remote & Shell'],
      ['inspect', 'Inspect & Code'],
    ],
  );
});

test('partitionRailModules groups all 13 modules into 4 clusters and pins bottom modules', () => {
  const specs: ModuleSpec[] = [
    spec('services', 10, { group: 'stack', groupOrder: 10 }),
    spec('workspaces', 15, { group: 'stack', groupOrder: 30 }),
    spec('remotes', 16, { group: 'remote', groupOrder: 30 }),
    spec('sites', 20, { group: 'stack', groupOrder: 20 }),
    spec('logs', 30, { group: 'inspect', groupOrder: 10 }),
    spec('ssh', 40, { group: 'remote', groupOrder: 20 }),
    spec('database', 50, { group: 'data', groupOrder: 10 }),
    spec('redis', 60, { group: 'data', groupOrder: 20 }),
    spec('http', 70, { group: 'data', groupOrder: 30 }),
    spec('reviews', 80, { group: 'inspect', groupOrder: 20 }),
    spec('terminal', 90, { group: 'remote', groupOrder: 10 }),
    spec('plugins', 105, { group: 'inspect', groupOrder: 30 }),
    spec('settings', 999, { pinnedBottom: true, required: true }),
  ];

  // Backend manifest order overlays must not disturb frontend cluster placement or intra-cluster order.
  const merged = mergeModulesWithManifests(
    specs,
    specs.map((m) => ({
      id: m.id,
      label: m.label,
      description: m.description,
      icon: m.icon,
      order: m.order,
      defaultEnabled: true,
      pinnedBottom: m.pinnedBottom,
      required: m.required,
    })),
  );

  const rail = partitionRailModules(merged);
  assert.deepEqual(
    rail.groups.map((g) => ({ id: g.id, label: g.label, ids: g.modules.map((m) => m.id) })),
    [
      { id: 'stack', label: 'Local Stack', ids: ['services', 'sites', 'workspaces'] },
      { id: 'data', label: 'Data & API', ids: ['database', 'redis', 'http'] },
      { id: 'remote', label: 'Remote & Shell', ids: ['terminal', 'ssh', 'remotes'] },
      { id: 'inspect', label: 'Inspect & Code', ids: ['logs', 'reviews', 'plugins'] },
    ],
  );
  assert.deepEqual(
    rail.top.map((m) => m.id),
    [
      'services',
      'sites',
      'workspaces',
      'database',
      'redis',
      'http',
      'terminal',
      'ssh',
      'remotes',
      'logs',
      'reviews',
      'plugins',
    ],
  );
  assert.deepEqual(
    rail.bottom.map((m) => m.id),
    ['settings'],
  );
});

test('groupRailModules omits empty clusters and places ungrouped modules last', () => {
  const clusters = groupRailModules([
    spec('custom', 5),
    spec('logs', 30, { group: 'inspect' as ModuleGroup }),
    spec('services', 10, { group: 'stack' as ModuleGroup }),
  ]);
  assert.deepEqual(
    clusters.map((c) => ({ id: c.id, ids: c.modules.map((m) => m.id) })),
    [
      { id: 'stack', ids: ['services'] },
      { id: 'inspect', ids: ['logs'] },
      { id: 'other', ids: ['custom'] },
    ],
  );
});
