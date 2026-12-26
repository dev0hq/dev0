import assert from 'node:assert/strict';
import { register } from 'node:module';
import test from 'node:test';

const prodEnvUrl = new URL('../../lib/prodEnv.ts', import.meta.url).href;
const loaderSrc = `
export async function resolve(specifier, context, nextResolve) {
  if (specifier === '../../lib/prodEnv') {
    return { url: ${JSON.stringify(prodEnvUrl)}, shortCircuit: true };
  }
  if (specifier === '../../modules/sites/api') {
    return {
      url: 'data:text/javascript,' + encodeURIComponent('export const sitesApi = {};'),
      shortCircuit: true,
    };
  }
  return nextResolve(specifier, context);
}
`;
register(`data:text/javascript,${encodeURIComponent(loaderSrc)}`);

const {
  buildInspectorTabs,
  buildManifestPreview,
  filterSitesList,
  getEditorAriaLabel,
  getEditorLang,
  isSafeHostname,
  normalizeWatcherPath,
  resolveSitePHPPort,
  summarizeWorktreeStacks,
  watcherMatchesSite,
  worktreeSlug,
} = await import('./sitesViewHelpers.ts');

test('normalizeWatcherPath and watcherMatchesSite handle Windows drive casing', () => {
  assert.equal(normalizeWatcherPath('D:\\Sites\\App\\\\'), 'd:/sites/app');
  assert.equal(normalizeWatcherPath('/var/www/app/'), '/var/www/app');
  assert.equal(normalizeWatcherPath(''), '');

  const site = { name: 'app', path: 'D:\\Sites\\App' } as never;
  assert.equal(watcherMatchesSite({ site: 'app', workDir: '' } as never, site), true);
  assert.equal(watcherMatchesSite({ site: 'other', workDir: 'd:/sites/app/frontend' } as never, site), true);
  assert.equal(watcherMatchesSite({ site: 'other', workDir: 'd:/sites/app2' } as never, site), false);
});

test('summarizeWorktreeStacks and filterSitesList filter by query and worktree set', () => {
  const summary = summarizeWorktreeStacks([
    { domain: 'feat-a.app.test', siteDomain: 'app.test' },
    { domain: 'feat-b.app.test', siteDomain: 'APP.TEST' },
  ]);
  assert.equal(summary.countByParent.get('app.test'), 2);

  const sites = [
    { name: 'app', domain: 'app.test', runtime: 'php', git: { branch: 'main' } },
    { name: 'wt', domain: 'feat-a.app.test', runtime: 'php', git: { branch: 'feat/a' } },
  ] as never;
  assert.equal(filterSitesList(sites, '', 'worktrees', summary.domains).length, 1);
  assert.equal(filterSitesList(sites, 'feat/a', 'all', summary.domains).length, 1);
  assert.equal(filterSitesList(sites, 'missing', 'all', summary.domains).length, 0);
});

test('worktreeSlug, isSafeHostname, and resolveSitePHPPort handle edge cases', () => {
  assert.equal(worktreeSlug('Feat/Add_OAuth 2.0!!'), 'feat-add-oauth-2-0');
  assert.equal(worktreeSlug('***'), 'wt');
  assert.ok(worktreeSlug('a'.repeat(80)).length <= 50);

  assert.equal(isSafeHostname('shop.test'), true);
  assert.equal(isSafeHostname('-bad.test'), false);
  assert.equal(isSafeHostname('bad host.test'), false);
  assert.equal(isSafeHostname(''), false);

  const phpVers = [
    { version: '8.3.10', port: 9083 },
    { version: '8.4.2', port: 9084 },
  ] as never;
  assert.equal(resolveSitePHPPort({ runtime: 'static', manifest: null } as never, phpVers), 0);
  assert.equal(resolveSitePHPPort({ runtime: 'php', manifest: { phpVersion: '8.4' } } as never, phpVers), 9084);
  assert.equal(resolveSitePHPPort({ runtime: 'php', manifest: null } as never, phpVers), 9083);
});

test('buildInspectorTabs, editor helpers, and buildManifestPreview produce expected metadata', () => {
  const repoSite = {
    name: 'shop',
    domain: 'shop.test',
    runtime: 'php',
    git: { isRepo: true },
    manifest: null,
  } as never;
  const tabs = buildInspectorTabs(repoSite, 2, 1, 3);
  assert.ok(tabs.some((t) => t.id === 'gitdiff'));
  assert.equal(tabs.find((t) => t.id === 'worktrees')?.count, 3);
  assert.equal(tabs.find((t) => t.id === 'watchers')?.count, 2);

  assert.equal(getEditorLang('gitdiff'), 'diff');
  assert.equal(getEditorLang('manifest'), 'json');
  assert.equal(getEditorLang('vhost'), 'conf');
  assert.match(getEditorAriaLabel('env', repoSite), /shop\.test/);

  const preview = JSON.parse(buildManifestPreview(repoSite, [{ version: '8.4', port: 9084 }] as never, 'cursor', []));
  assert.equal(preview.phpVersion, '8.4');
  assert.equal(preview.editor, 'cursor');
});
