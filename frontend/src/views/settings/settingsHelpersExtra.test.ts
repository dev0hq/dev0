import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const uiUrl = new URL('../../lib/ui.ts', import.meta.url).href;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../lib/ui') {
    return { url: ${JSON.stringify(uiUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

function installMockLocalStorage() {
  const store = new Map<string, string>();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, v);
      },
    },
  });
  return store;
}

const {
  ALLOWED_SETTINGS_TABS,
  DEFAULT_DAEMON_CONFIG,
  DEFAULT_KEYBINDINGS,
  DEFAULT_PROXY_CONFIG,
  DEFAULT_REMOTES_CONFIG,
  DENSITY_ITEMS,
  SETTINGS_TABS,
  THEME_ITEMS,
  WEB_SERVER_ITEMS,
  appearanceSlice,
  cloneConfig,
  loadSettingsTab,
  validateAccent,
  validateFontSize,
  validateMcpPort,
  validateRemotesTimeout,
  validateRetention,
} = await import('./settingsHelpers.ts');

test('ALLOWED_SETTINGS_TABS matches SETTINGS_TABS ordering exactly', () => {
  assert.deepEqual(
    ALLOWED_SETTINGS_TABS,
    SETTINGS_TABS.map((t) => t.id),
  );
  assert.equal(ALLOWED_SETTINGS_TABS.length, 6);
});

test('default daemon, remotes, proxy, and keybinding configs stay conservative', () => {
  assert.equal(DEFAULT_DAEMON_CONFIG.enabled, false);
  assert.equal(DEFAULT_DAEMON_CONFIG.ownDataPlane, false);
  assert.equal(DEFAULT_DAEMON_CONFIG.idleTimeoutSec, 300);
  assert.equal(DEFAULT_REMOTES_CONFIG.defaultTimeoutSec, 30);
  assert.equal(DEFAULT_REMOTES_CONFIG.allowAutoTunnel, false);
  assert.equal(DEFAULT_PROXY_CONFIG.engine, 'nginx');
  assert.equal(DEFAULT_PROXY_CONFIG.httpPort, 80);
  assert.equal(DEFAULT_PROXY_CONFIG.httpsPort, 443);
  assert.equal(DEFAULT_KEYBINDINGS.palette, 'Ctrl+K');
});

test('select item lists expose unique values including native proxy engine', () => {
  assert.deepEqual(
    THEME_ITEMS.map((i) => i.value),
    ['system', 'dark', 'light'],
  );
  assert.deepEqual(
    DENSITY_ITEMS.map((i) => i.value),
    ['comfortable', 'compact'],
  );
  assert.ok(WEB_SERVER_ITEMS.some((i) => i.value === 'native'));
});

test('cloneConfig creates an isolated deep copy', () => {
  const original = { wwwRoots: ['C:\\www'], daemon: { enabled: false } } as never;
  const copy = cloneConfig(original);
  copy.wwwRoots.push('D:\\extra');
  assert.deepEqual((original as { wwwRoots: string[] }).wwwRoots, ['C:\\www']);
});

test('appearanceSlice extracts only the four appearance keys', () => {
  const slice = appearanceSlice({
    theme: 'dark',
    density: 'compact',
    fontSize: 13,
    accentOverride: '#E5A93B',
    tld: 'test',
  } as never);
  assert.deepEqual(Object.keys(slice).sort(), ['accentOverride', 'density', 'fontSize', 'theme']);
  assert.equal(slice.theme, 'dark');
});

test('loadSettingsTab reads persisted pref, normalizes aliases, and falls back to general', () => {
  const store = installMockLocalStorage();
  assert.equal(loadSettingsTab(), 'general');

  store.set('dev0-pref-settingsTab', 'paths');
  assert.equal(loadSettingsTab(), 'stack');

  store.set('dev0-pref-settingsTab', 'unknown-tab');
  assert.equal(loadSettingsTab(), 'general');
});

test('validators reject negative, decimal, and out-of-range values', () => {
  assert.notEqual(validateMcpPort('-1'), '');
  assert.notEqual(validateMcpPort('3.14'), '');
  assert.equal(validateMcpPort('65535'), '');

  assert.equal(validateFontSize('12'), '');
  assert.equal(validateFontSize('18'), '');
  assert.notEqual(validateFontSize('19'), '');

  assert.equal(validateRetention('1'), '');
  assert.equal(validateRetention('100'), '');
  assert.notEqual(validateRetention('101'), '');

  assert.equal(validateRemotesTimeout('5'), '');
  assert.equal(validateRemotesTimeout('600'), '');
  assert.notEqual(validateRemotesTimeout('601'), '');

  assert.notEqual(validateAccent('#fff'), '');
  assert.equal(validateAccent('#12abEF'), '');
});
