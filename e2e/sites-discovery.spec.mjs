import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installSitesRuntime(page, { sites = [] } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const svcIds = readBindingCallIds('servicesapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sitesIds, 'ListSites', sites);
  bind(sitesIds, 'ListWorktreeStacks', []);
  bind(sitesIds, 'GitListBranches', []);
  bind(sitesIds, 'GetPHPVersions', []);
  bind(sitesIds, 'ListEditors', []);
  bind(sitesIds, 'ReadSiteEnv', '');
  bind(svcIds, 'ListWatchers', []);

  const bootstrapId = shellIds.get('Bootstrap');
  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    if (payload.object === 0 && methodId === bootstrapId) {
      const response = await route.fetch();
      const body = await response.json();
      body.sites = sites;
      if (body.moduleData && typeof body.moduleData === 'object') {
        body.moduleData.sites = sites;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
      return;
    }
    if (payload.object === 0 && handlers.has(methodId)) {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(handlers.get(methodId)),
      });
      return;
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: '[]' });
  });

  await page.addInitScript(() => {
    window.wails = { invoke: () => {} };
  });
}

const SAMPLE_SITES = [
  {
    id: 'storefront',
    name: 'storefront',
    domain: 'storefront.test',
    path: 'C:\\www\\storefront',
    docRoot: 'C:\\www\\storefront\\public',
    runtime: 'php',
    proxyPort: 0,
    tlsEnabled: true,
    hasEnv: false,
    git: { isRepo: false, branch: '', dirty: 0, summary: '' },
  },
  {
    id: 'docs',
    name: 'docs',
    domain: 'docs.test',
    path: 'C:\\www\\docs',
    docRoot: 'C:\\www\\docs',
    runtime: 'static',
    proxyPort: 0,
    tlsEnabled: false,
    hasEnv: false,
    git: { isRepo: false, branch: '', dirty: 0, summary: '' },
  },
];

test.describe('Sites Discovery & Filtering E2E', () => {
  attachErrorCollectors(test);

  test('renders Sites list and filter controls cleanly at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await expect(page.getByRole('searchbox', { name: 'Filter sites' })).toBeVisible();
    await expect(page.getByText('storefront.test').first()).toBeVisible();
    await expect(page.getByText('docs.test').first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'sites 1280x720');
  });

  test('filters sites list and shows empty state when unmatched', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    const filter = page.getByRole('searchbox', { name: 'Filter sites' });
    await filter.fill('zzz-no-match');
    await expect(page.getByText('No matching sites')).toBeVisible();

    await page.getByLabel('Clear filter').click();
    await expect(page.getByText('storefront.test').first()).toBeVisible();
  });

  test('renders empty state gracefully when no local sites are discovered', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: [] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await expect(page.getByText('No sites found')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'sites empty 1280x720');
  });

  test('preserves Sites layout across narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await assertNoHorizontalOverflow(page, 'sites narrow 1024x680');
  });

  test('keeps Sites layout clean across light and dark theme switches', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await dialog.getByLabel('Filter commands').fill('Theme: Light');
    await dialog.getByRole('option', { name: 'Theme: Light', exact: true }).click();
    await assertNoHorizontalOverflow(page, 'sites light 1280x720');

    await page.getByRole('button', { name: 'Open command palette' }).click();
    await dialog.getByLabel('Filter commands').fill('Theme: Dark');
    await dialog.getByRole('option', { name: 'Theme: Dark', exact: true }).click();
    await assertNoHorizontalOverflow(page, 'sites dark 1280x720');
  });
});
