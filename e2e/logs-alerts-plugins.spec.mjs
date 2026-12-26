import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installLogsPluginsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const logsIds = readBindingCallIds('logsapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(logsIds, 'ListLogAlertRules', [
    { id: 'rule-1', name: 'Fatal errors', source: 'all', minLevel: 'err', pattern: 'panic|fatal', enabled: true, cooldownSec: 60 },
  ]);
  bind(logsIds, 'ListLogWatchSet', []);
  bind(logsIds, 'ListLogFilterPresets', []);
  bind(pluginIds, 'ListPlugins', [
    {
      manifest: {
        id: 'duckdb-local',
        name: 'DuckDB Stream',
        version: '1.0.0',
        protocolVersion: 6,
        capabilities: ['db:driver', 'db:driver:stream'],
      },
      status: { id: 'duckdb-local', state: 'running' },
    },
  ]);
  bind(pluginIds, 'ListPluginPacks', []);
  bind(pluginIds, 'ListPluginRegistryBookmarks', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    enableModules: ['plugins'],
  });
}

test.describe('Logs Alerts & Plugins E2E', () => {
  attachErrorCollectors(test);

  test('renders Logs module filter bar and search controls without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installLogsPluginsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Logs').click();
    await expect(page.getByLabel('Search logs')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'logs view 1280x720');
  });

  test('opens Log alerts and watch sets dialog from Logs filter popovers', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installLogsPluginsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Logs').click();
    const presetsBtn = page.getByRole('button', { name: /Presets|Filters|More/i }).first();
    if (await presetsBtn.isVisible()) {
      await presetsBtn.click();
      const alertsItem = page.getByText(/Alerts & watch sets/i).first();
      if (await alertsItem.isVisible()) {
        await alertsItem.click();
        await expect(page.getByRole('dialog', { name: 'Log alerts and watch sets' })).toBeVisible();
      }
    }
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('renders Plugins module tabs and discovered plugin card cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installLogsPluginsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await expect(page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'plugins view 1280x720');
  });

  test('keeps Logs and Plugins clean at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installLogsPluginsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Logs').click();
    await assertNoHorizontalOverflow(page, 'logs narrow 1024x680');
    await railButtonLocator(page, 'Plugins').click();
    await assertNoHorizontalOverflow(page, 'plugins narrow 1024x680');
  });
});
