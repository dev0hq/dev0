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
  const mock = {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => {
      store.set(k, String(v));
    },
    removeItem: (k: string) => {
      store.delete(k);
    },
    clear: () => store.clear(),
  };
  Object.defineProperty(globalThis, 'localStorage', { value: mock, configurable: true });
  return store;
}

const {
  SHA256_RE,
  loadRecentWorkspaceDirs,
  rememberWorkspaceDir,
  resolveBundleOutputPath,
  sanitizeBundleBaseName,
  shortDirLabel,
} = await import('./workspacesHelpers.ts');

test('SHA256_RE accepts 64-char hex strings and rejects invalid digests', () => {
  assert.equal(SHA256_RE.test('a'.repeat(64)), true);
  assert.equal(SHA256_RE.test('0123456789abcdefABCDEF'.repeat(3).slice(0, 64)), true);
  assert.equal(SHA256_RE.test('a'.repeat(63)), false);
  assert.equal(SHA256_RE.test('a'.repeat(65)), false);
  assert.equal(SHA256_RE.test('g'.repeat(64)), false);
  assert.equal(SHA256_RE.test(''), false);
});

test('loadRecentWorkspaceDirs handles empty, malformed, and mixed JSON storage', () => {
  const store = installMockLocalStorage();
  assert.deepEqual(loadRecentWorkspaceDirs(), []);

  store.set('dev0-pref-workspacesRecentDirs', '{not-json');
  assert.deepEqual(loadRecentWorkspaceDirs(), []);

  store.set('dev0-pref-workspacesRecentDirs', '{"a":1}');
  assert.deepEqual(loadRecentWorkspaceDirs(), []);

  store.set('dev0-pref-workspacesRecentDirs', JSON.stringify(['C:/app1', 42, null, '/srv/app2']));
  assert.deepEqual(loadRecentWorkspaceDirs(), ['C:/app1', '/srv/app2']);
});

test('rememberWorkspaceDir trims, deduplicates case-insensitively, promotes, and caps at 8', () => {
  const store = installMockLocalStorage();
  const initial = ['/a', '/b', '/c'];
  assert.equal(rememberWorkspaceDir(initial, '   '), initial);

  const promoted = rememberWorkspaceDir(initial, '  /B  ');
  assert.deepEqual(promoted, ['/B', '/a', '/c']);
  assert.equal(store.get('dev0-pref-workspacesLastDir'), '/B');
  assert.deepEqual(JSON.parse(store.get('dev0-pref-workspacesRecentDirs') ?? '[]'), ['/B', '/a', '/c']);

  const many = ['/1', '/2', '/3', '/4', '/5', '/6', '/7', '/8'];
  const capped = rememberWorkspaceDir(many, '/9');
  assert.equal(capped.length, 8);
  assert.equal(capped[0], '/9');
  assert.equal(capped.includes('/8'), false);
});

test('shortDirLabel handles Windows paths, POSIX paths, trailing slashes, and bare names', () => {
  assert.equal(shortDirLabel('C:\\Users\\dev\\my-app\\'), 'my-app');
  assert.equal(shortDirLabel('/home/dev/project/'), 'project');
  assert.equal(shortDirLabel('workspace'), 'workspace');
  assert.equal(shortDirLabel(''), '');
});

test('sanitizeBundleBaseName normalizes names and defaults blank input to team', () => {
  assert.equal(sanitizeBundleBaseName('  My Team App!  '), 'my-team-app');
  assert.equal(sanitizeBundleBaseName('alpha_beta.v2'), 'alpha_beta.v2');
  assert.equal(sanitizeBundleBaseName('---'), 'team');
  assert.equal(sanitizeBundleBaseName('   '), 'team');
});

test('resolveBundleOutputPath appends suffix, respects existing suffix, and matches path separator', () => {
  assert.equal(resolveBundleOutputPath('', 'team'), '');
  assert.equal(resolveBundleOutputPath('/tmp/out', '   '), '');
  assert.equal(resolveBundleOutputPath('/tmp/out/', 'acme'), '/tmp/out/acme.dev0.bundle');
  assert.equal(resolveBundleOutputPath('/tmp/out', 'acme.DEV0.BUNDLE'), '/tmp/out/acme.DEV0.BUNDLE');
  assert.equal(resolveBundleOutputPath('C:\\dev\\bundles\\', 'team'), 'C:\\dev\\bundles\\team.dev0.bundle');
  assert.equal(resolveBundleOutputPath('C:/dev\\bundles', 'team'), 'C:/dev\\bundles/team.dev0.bundle');
});
