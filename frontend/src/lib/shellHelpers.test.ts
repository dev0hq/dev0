import assert from 'node:assert/strict';
import test from 'node:test';
import {
  clampLogDrawerHeight,
  computeNextModuleToggleConfig,
  pruneVisitedKeepAlive,
  removeModalEntry,
  resolveAllowedView,
} from './shellHelpers.ts';
import type { ModuleSpec } from './moduleTypes.ts';
import type { Config } from './types.ts';

function makeMod(id: string, extra: Partial<ModuleSpec> = {}): ModuleSpec {
  return {
    id,
    label: id,
    description: id,
    icon: id,
    order: 10,
    defaultEnabled: true,
    load: async () => ({ default: {} as never }),
    ...extra,
  };
}

test('clampLogDrawerHeight enforces 96..360 bounds with 160 fallback', () => {
  assert.equal(clampLogDrawerHeight(''), 160);
  assert.equal(clampLogDrawerHeight('not-a-number'), 160);
  assert.equal(clampLogDrawerHeight('24'), 96);
  assert.equal(clampLogDrawerHeight('220'), 220);
  assert.equal(clampLogDrawerHeight('900'), 360);
});

test('resolveAllowedView falls back cleanly when target view is hidden', () => {
  const visible = [makeMod('services'), makeMod('settings', { required: true })];
  assert.equal(resolveAllowedView(visible, 'services'), 'services');
  assert.equal(resolveAllowedView(visible, 'redis'), 'services');
  assert.equal(resolveAllowedView([], 'redis'), 'settings');
});

test('pruneVisitedKeepAlive drops disabled module entries', () => {
  const pruned = pruneVisitedKeepAlive({ terminal: true, ssh: true, logs: false }, new Set(['terminal', 'logs']));
  assert.deepEqual(pruned, { terminal: true, logs: false });
});

test('computeNextModuleToggleConfig protects required modules and minimum 2 visible tabs', () => {
  const all = [makeMod('services'), makeMod('sites'), makeMod('redis'), makeMod('settings', { required: true })];
  const cfg = {
    enabledModules: ['services', 'sites', 'settings'],
    disabledModules: ['redis'],
  } as Config;
  const visibleThree = [all[0], all[1], all[3]];

  assert.equal(computeNextModuleToggleConfig(all, visibleThree, cfg, 'settings'), null);

  const enabledRedis = computeNextModuleToggleConfig(all, visibleThree, cfg, 'redis');
  assert.ok(enabledRedis);
  assert.deepEqual(enabledRedis.disabledModules, []);
  assert.ok(enabledRedis.enabledModules.includes('redis'));

  const onlyTwo = {
    enabledModules: ['services', 'settings'],
    disabledModules: ['sites', 'redis'],
  } as Config;
  const visibleTwo = [all[0], all[3]];
  assert.equal(computeNextModuleToggleConfig(all, visibleTwo, onlyTwo, 'services'), null);
});

test('removeModalEntry returns null when already closed and deletes open key', () => {
  assert.equal(removeModalEntry({ doctor: true }, 'mailpit'), null);
  assert.deepEqual(removeModalEntry({ doctor: true, mailpit: true }, 'doctor'), { mailpit: true });
});
