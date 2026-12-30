import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const helpersUrl = new URL('./workspacesHelpers.ts', import.meta.url).href;
const uiUrl = new URL('../../lib/ui.ts', import.meta.url).href;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === './workspacesHelpers') {
    return { url: ${JSON.stringify(helpersUrl)}, shortCircuit: true };
  }
  if (specifier === '../../lib/ui') {
    return { url: ${JSON.stringify(uiUrl)}, shortCircuit: true };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const { buildWorkspaceRailEntries, getTrustHookEntries, nextRailDirForArrowKey } =
  await import('./workspacesViewHelpers.ts');

test('buildWorkspaceRailEntries merges local sites and recent dirs with site precedence', () => {
  const entries = buildWorkspaceRailEntries(
    [
      { name: 'shop', domain: 'shop.test', path: 'C:\\www\\shop', runtime: 'php', tlsEnabled: true },
      { name: 'api', domain: '', path: '/srv/api', runtime: 'node', tlsEnabled: false },
      { name: 'blank', domain: 'blank.test', path: '   ', runtime: 'static', tlsEnabled: false },
    ],
    ['c:\\www\\shop', '/srv/recent-one/', ''],
  );

  assert.equal(entries.length, 3);
  assert.deepEqual(entries[0], { path: 'C:\\www\\shop', label: 'shop.test', subtitle: 'C:\\www\\shop', isSite: true });
  assert.deepEqual(entries[1], { path: '/srv/api', label: 'api', subtitle: '/srv/api', isSite: true });
  assert.deepEqual(entries[2], {
    path: '/srv/recent-one/',
    label: 'recent-one',
    subtitle: '/srv/recent-one/',
    isSite: false,
  });
});

test('buildWorkspaceRailEntries deduplicates repeated sites case-insensitively', () => {
  const entries = buildWorkspaceRailEntries(
    [
      { name: 'first', domain: 'first.test', path: '/srv/App', runtime: 'php', tlsEnabled: false },
      { name: 'second', domain: 'second.test', path: '/srv/app', runtime: 'php', tlsEnabled: false },
    ],
    ['/SRV/APP'],
  );
  assert.equal(entries.length, 1);
  assert.equal(entries[0].label, 'first.test');
});

test('getTrustHookEntries returns empty array for null inspection or missing hooks', () => {
  assert.deepEqual(getTrustHookEntries(null), []);
  assert.deepEqual(getTrustHookEntries({} as never), []);
  assert.deepEqual(getTrustHookEntries({ manifest: {} } as never), []);
});

test('getTrustHookEntries filters out blank and whitespace-only hook commands', () => {
  const hooks = getTrustHookEntries({
    manifest: {
      hooks: {
        up: 'npm run dev',
        down: '   ',
        afterPull: '',
        test: 'npm test',
      },
    },
  } as never);
  assert.deepEqual(hooks, [
    ['up', 'npm run dev'],
    ['test', 'npm test'],
  ]);
});

test('nextRailDirForArrowKey returns null when rail is empty', () => {
  assert.equal(nextRailDirForArrowKey([], '/a', 'ArrowDown'), null);
  assert.equal(nextRailDirForArrowKey([], '/a', 'ArrowUp'), null);
});

test('nextRailDirForArrowKey wraps smoothly for ArrowDown and ArrowUp', () => {
  const entries = [
    { path: '/one', label: 'one', subtitle: '/one', isSite: true },
    { path: '/two', label: 'two', subtitle: '/two', isSite: true },
    { path: '/three', label: 'three', subtitle: '/three', isSite: false },
  ];

  assert.equal(nextRailDirForArrowKey(entries, '/one', 'ArrowDown'), '/two');
  assert.equal(nextRailDirForArrowKey(entries, '/three', 'ArrowDown'), '/one');
  assert.equal(nextRailDirForArrowKey(entries, '/one', 'ArrowUp'), '/three');
  assert.equal(nextRailDirForArrowKey(entries, '/two', 'ArrowUp'), '/one');
});

test('nextRailDirForArrowKey handles unmatched currentDir and case-insensitive matching', () => {
  const entries = [
    { path: 'C:\\One', label: 'one', subtitle: 'C:\\One', isSite: true },
    { path: 'C:\\Two', label: 'two', subtitle: 'C:\\Two', isSite: false },
  ];

  assert.equal(nextRailDirForArrowKey(entries, 'c:\\one', 'ArrowDown'), 'C:\\Two');
  assert.equal(nextRailDirForArrowKey(entries, 'missing', 'ArrowDown'), 'C:\\One');
  assert.equal(nextRailDirForArrowKey(entries, 'missing', 'ArrowUp'), 'C:\\Two');
});
