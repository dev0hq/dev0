import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installPluginsRegistryRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(pluginIds, 'ListPlugins', [
    {
      manifest: {
        id: 'duckdb-local',
        name: 'DuckDB Stream',
        version: '1.2.0',
        capabilities: ['db:driver', 'db:driver:stream'],
      },
      approved: true,
      digestOk: true,
      running: true,
      protocolVersion: 8,
    },
  ]);
  bind(pluginIds, 'ListPacksDetailed', { packs: [], errors: [] });
  bind(pluginIds, 'ReloadPacks', { packs: [], errors: [] });
  bind(pluginIds, 'ListRegistryBookmarks', []);
  bind(pluginIds, 'OfficialRegistryPreset', {
    id: 'official-dev0',
    name: 'Official dev0 Registry',
    url: 'https://dev0hq.github.io/plugin-registry/index.json',
    official: true,
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    enableModules: ['plugins'],
  });
}

test.describe('Plugins & Registry E2E', () => {
  attachErrorCollectors(test);

  test('renders Plugins tablist with Plugins, Packs, and Registry tabs', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    const tablist = page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' });
    await expect(tablist).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Plugins/ })).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Packs/ })).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Registry/ })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'plugins tabs 1280x720');
  });

  test('switches cleanly across Plugins, Packs, and Registry tabs', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    const tablist = page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' });
    for (const label of [/Packs/, /Registry/, /Plugins/]) {
      await tablist.getByRole('tab', { name: label }).click();
      await assertNoHorizontalOverflow(page, `plugins tab ${label}`);
    }
  });

  test('surfaces mocked approved plugin entry inside Plugins tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await expect(page.getByText('DuckDB Stream').first()).toBeVisible();
  });

  test('keeps Plugins layout clean at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await assertNoHorizontalOverflow(page, 'plugins narrow 1024x680');
  });

  test('keeps shell landmarks visible while browsing Registry tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' }).getByRole('tab', { name: /Registry/ }).click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });
});
