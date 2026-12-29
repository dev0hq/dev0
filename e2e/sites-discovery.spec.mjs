import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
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
  bind(svcIds, 'ListWatchers', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

const SAMPLE_SITES = [
  { name: 'storefront', domain: 'storefront.test', path: 'C:\\www\\storefront', runtime: 'php', tlsEnabled: true },
  { name: 'docs', domain: 'docs.test', path: 'C:\\www\\docs', runtime: 'static', tlsEnabled: false },
];

test.describe('Sites Discovery & Filtering E2E', () => {
  attachErrorCollectors(test);

  test('renders Sites list and filter controls cleanly at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await expect(page.getByLabel('Filter sites')).toBeVisible();
    await expect(page.getByText('storefront.test').first()).toBeVisible();
    await expect(page.getByText('docs.test').first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'sites 1280x720');
  });

  test('filters sites list and shows empty state when unmatched', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSitesRuntime(page, { sites: SAMPLE_SITES });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    const filter = page.getByLabel('Filter sites');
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
