import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const mockSrc = `
export const state = {
  cacheCalls: [],
  invalidated: [],
  pruned: 0,
  saveStackProfile: null,
  applyStackImport: null,
};
export const coreApi = {
  getSecretsHealth: async () => 'Windows Credential Manager',
  saveFileWithDialog: async (title, name, label, pattern, content) => \`saved:\${name}:\${content.length}\`,
};
export const runtimeApi = {
  listEditors: async () => [{ id: 'code', name: 'VS Code' }],
  scanExternalStacks: async (extraDir) => [{ name: 'herd', path: extraDir }],
  applyStackImport: async (st, incPhp, incApache, port) => {
    state.applyStackImport = { st, incPhp, incApache, port };
    return { imported: true };
  },
};
export const databaseApi = {
  pruneBackupsNow: async () => {
    state.pruned += 1;
    return 7;
  },
};
export const settingsApi = {
  exportEncryptedProfile: async (pass) => \`enc:\${pass}\`,
  importEncryptedProfile: async (blob, pass) => ({ blob, pass }),
  exportProfile: async () => '{"ok":true}',
  saveStackProfile: async (p) => {
    state.saveStackProfile = p;
    return p;
  },
  applyStackProfile: async (name) => ({ applied: name }),
  deleteStackProfile: async (name) => ({ deleted: name }),
};
export const cachedFetch = async (key, ttl, fn, force) => {
  state.cacheCalls.push({ key, ttl, force });
  return fn();
};
export const invalidateCache = (key) => {
  state.invalidated.push(key);
};
export const SETTINGS_TABS = [
  { id: 'general' }, { id: 'appearance' }, { id: 'stack' },
  { id: 'security' }, { id: 'ai' }, { id: 'modules' },
];
`;
const mockUrl = `data:text/javascript,${encodeURIComponent(mockSrc)}`;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if ([
    '../../lib/coreApi',
    '../../lib/ttlCache',
    '../../modules/database/api',
    '../../modules/settings/api',
    './settingsHelpers',
  ].includes(specifier)) {
    return { url: ${JSON.stringify(mockUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { state } = (await import(mockUrl)) as {
  state: {
    cacheCalls: Array<{ key: string; ttl: number; force: boolean }>;
    invalidated: string[];
    pruned: number;
    saveStackProfile: unknown;
    applyStackImport: unknown;
  };
};
const {
  applyExternalStackImport,
  buildCustomEditorEntry,
  computeNextTabIndex,
  computeToggledModules,
  invalidateAfterSave,
  loadEditorsCached,
  loadSecretsHealthCached,
  mergeConfigFields,
  pruneBackupsAndInvalidate,
  sanitizeConfigForSave,
  saveStackProfileEntry,
} = await import('./settingsActions.ts');

test('computeNextTabIndex handles arrows, Home/End, wrapping, and invalid inputs', () => {
  assert.equal(computeNextTabIndex('ArrowRight', 5, 6), 0);
  assert.equal(computeNextTabIndex('ArrowDown', 1, 6), 2);
  assert.equal(computeNextTabIndex('ArrowLeft', 0, 6), 5);
  assert.equal(computeNextTabIndex('ArrowUp', 2, 6), 1);
  assert.equal(computeNextTabIndex('Home', 4, 6), 0);
  assert.equal(computeNextTabIndex('End', 1, 6), 5);
  assert.equal(computeNextTabIndex('Enter', 1, 6), -1);
  assert.equal(computeNextTabIndex('ArrowRight', 0, 0), -1);
});

test('mergeConfigFields deep-clones selected fields into both draft and baseline', () => {
  const draft = { wwwRoots: ['a'], tld: 'old' } as never;
  const base = { wwwRoots: ['b'], tld: 'base' } as never;
  const src = { wwwRoots: ['c'], tld: 'new' } as never;

  const merged = mergeConfigFields(draft, base, src, ['wwwRoots']);
  assert.deepEqual(merged.draft.wwwRoots, ['c']);
  assert.deepEqual(merged.baseline.wwwRoots, ['c']);
  assert.equal(merged.draft.tld, 'old');
  assert.equal(merged.baseline.tld, 'base');

  merged.draft.wwwRoots.push('mutated');
  assert.deepEqual(merged.baseline.wwwRoots, ['c']);
  assert.deepEqual((src as { wwwRoots: string[] }).wwwRoots, ['c']);
});

test('computeToggledModules protects required modules and enforces minimum of 2 enabled', () => {
  const modules = [{ id: 'services', required: true }, { id: 'sites' }, { id: 'plugins' }] as never;

  assert.equal(
    computeToggledModules(
      modules,
      { enabledModules: ['services', 'sites'], disabledModules: ['plugins'] } as never,
      'services',
    ),
    null,
  );

  const enabled = computeToggledModules(
    modules,
    { enabledModules: ['services', 'sites'], disabledModules: ['plugins'] } as never,
    'plugins',
  );
  assert.deepEqual(enabled, { enabledModules: ['services', 'sites', 'plugins'], disabledModules: [] });

  const refused = computeToggledModules(
    modules,
    { enabledModules: ['services', 'sites'], disabledModules: ['plugins'] } as never,
    'sites',
  );
  assert.deepEqual(refused, { error: 'At least two modules must remain enabled.' });
});

test('buildCustomEditorEntry slugifies id, splits args, and defaults empty args', () => {
  const custom = buildCustomEditorEntry('  My Editor++  ', ' C:\\ed.exe ', '--wait   {{.Path}}');
  assert.deepEqual(custom, { id: 'my-editor', name: 'My Editor++', path: 'C:\\ed.exe', args: ['--wait', '{{.Path}}'] });

  const fallback = buildCustomEditorEntry('!!!', '/bin/ed', '   ');
  assert.match(fallback.id, /^editor-\d+$/);
  assert.deepEqual(fallback.args, ['{{.Path}}']);
});

test('sanitizeConfigForSave trims scalar fields and drops blank wwwRoots', () => {
  const clean = sanitizeConfigForSave({
    tld: '  test  ',
    bindAddress: ' 127.0.0.1 ',
    accentOverride: ' #E5A93B ',
    wwwRoots: [' C:\\www ', '   ', '/srv/www'],
  } as never);
  assert.equal(clean.tld, 'test');
  assert.equal(clean.bindAddress, '127.0.0.1');
  assert.equal(clean.accentOverride, '#E5A93B');
  assert.deepEqual(clean.wwwRoots, ['C:\\www', '/srv/www']);
});

test('loadSecretsHealthCached and loadEditorsCached forward cache keys, TTLs, and force flags', async () => {
  state.cacheCalls.length = 0;
  assert.equal(await loadSecretsHealthCached(true), 'Windows Credential Manager');
  assert.deepEqual(await loadEditorsCached(false), [{ id: 'code', name: 'VS Code' }]);
  assert.deepEqual(state.cacheCalls, [
    { key: 'settings:secretsHealth', ttl: 45_000, force: true },
    { key: 'meta:editors', ttl: 60_000, force: false },
  ]);
});

test('pruneBackupsAndInvalidate prunes backups and invalidates db:backups cache', async () => {
  state.invalidated.length = 0;
  const count = await pruneBackupsAndInvalidate();
  assert.equal(count, 7);
  assert.equal(state.pruned, 1);
  assert.deepEqual(state.invalidated, ['db:backups']);
});

test('invalidateAfterSave clears settings:autostart and meta:editors', () => {
  state.invalidated.length = 0;
  invalidateAfterSave();
  assert.deepEqual(state.invalidated, ['settings:autostart', 'meta:editors']);
});

test('saveStackProfileEntry trims name and applyExternalStackImport masks apache flag', async () => {
  await saveStackProfileEntry('  Work  ', '8.4', 'code');
  assert.deepEqual(state.saveStackProfile, { name: 'Work', activePhp: '8.4', defaultEditor: 'code' });

  await applyExternalStackImport({ services: { apache: false } } as never, true, 8080);
  assert.deepEqual(state.applyStackImport, {
    st: { services: { apache: false } },
    incPhp: true,
    incApache: false,
    port: 8080,
  });
});
