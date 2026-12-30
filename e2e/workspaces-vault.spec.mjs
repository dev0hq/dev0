import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installWorkspacesRuntime(page, { withSite = true } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const wsIds = readBindingCallIds('workspacesapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(
    sitesIds,
    'ListSites',
    withSite
      ? [
          {
            name: 'shop',
            domain: 'shop.test',
            path: 'C:\\www\\shop',
            runtime: 'php',
            tlsEnabled: true,
          },
        ]
      : [],
  );
  bind(wsIds, 'ActiveWorkspace', '');
  bind(wsIds, 'ListWorkspaceOverlays', []);
  bind(wsIds, 'GetWorkspaceVaultStatus', {
    path: 'C:\\www\\shop',
    vaultExists: false,
    unsealedKeys: [],
  });
  bind(wsIds, 'InspectWorkspace', {
    path: 'C:\\www\\shop',
    hasManifest: false,
    hasLockfile: false,
    trusted: false,
    manifest: null,
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Workspaces & Vault E2E', () => {
  attachErrorCollectors(test);

  test('renders Workspaces rail and filter input without overflow at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.getByLabel('Filter workspaces or enter folder path')).toBeVisible();
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'workspaces 1280x720');
  });

  test('displays discovered local site entry in the workspace listbox', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page, { withSite: true });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toContainText('shop.test');
    await assertNoHorizontalOverflow(page, 'workspaces site entry');
  });

  test('filters discovered workspaces via search input', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page, { withSite: true });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    const input = page.getByLabel('Filter workspaces or enter folder path');
    await input.fill('nonexistent-workspace');
    await expect(page.locator('.fatal')).toHaveCount(0);
    await input.fill('');
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toContainText('shop.test');
  });

  test('preserves Workspaces layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await assertNoHorizontalOverflow(page, 'workspaces narrow 1024x680');
  });

  test('keeps shell landmarks intact when switching between Workspaces and Sites', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await railButtonLocator(page, 'Sites').click();
    await expect(page.locator('main.main')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'workspaces to sites');
  });
});
