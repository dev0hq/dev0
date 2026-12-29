import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
  workspaceTabLocator,
} from './helpers.mjs';

async function installFileAnalyticsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const conn = {
    id: 'analytics-pg-1',
    label: 'analytics-local',
    engine: 'postgres',
    host: '127.0.0.1',
    port: 5432,
    databaseName: 'app',
    env: 'local',
    readOnly: false,
  };

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sshIds, 'ListSSHHosts', []);
  bind(pluginIds, 'ListPlugins', []);
  bind(dbIds, 'ListDBConnections', [conn]);
  bind(dbIds, 'ListDBConnectionFolders', {});
  bind(dbIds, 'ListDBDatabases', [{ name: 'app', tableCount: 1, sizeBytes: 1024, isSystem: false }]);
  bind(dbIds, 'ListDBObjects', []);
  bind(dbIds, 'ListDBTables', []);
  bind(dbIds, 'ListDBSavedQueries', []);
  bind(dbIds, 'ListDBQueryHistory', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'InspectAnalyticsFile', {
    table: 'events',
    path: 'C:/data/events.jsonl',
    format: 'jsonl',
    sizeBytes: 2048,
    rowCount: 2,
    columns: ['id', 'event'],
  });
  bind(dbIds, 'RunFileAnalyticsQuery', {
    columns: ['id', 'event'],
    rows: [
      [1, 'signup'],
      [2, 'login'],
    ],
    rowCount: 2,
    durationMs: 4,
    sources: [],
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Database File Analytics E2E', () => {
  attachErrorCollectors(test);

  test('exposes Analytics sub-tab inside Database Query workspace', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installFileAnalyticsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('analytics-local').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await expect(page.getByRole('tab', { name: 'Analytics' })).toBeVisible();
  });

  test('activates Analytics tab with zero console errors or overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installFileAnalyticsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('analytics-local').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await page.getByRole('tab', { name: 'Analytics' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'file analytics 1280x720');
  });

  test('keeps Analytics tab readable at 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installFileAnalyticsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('analytics-local').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await page.getByRole('tab', { name: 'Analytics' }).click();
    await assertNoHorizontalOverflow(page, 'file analytics 1024x680');
  });

  test('navigates cleanly away from Analytics and back to Databases', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installFileAnalyticsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('analytics-local').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await page.getByRole('tab', { name: 'Analytics' }).click();
    await railButtonLocator(page, 'HTTP').click();
    await railButtonLocator(page, 'Databases').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('keeps Database workspace tablist intact alongside Analytics pane', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installFileAnalyticsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('analytics-local').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await page.getByRole('tab', { name: 'Analytics' }).click();
    await expect(page.getByRole('tablist', { name: 'Database workspace tabs' })).toBeVisible();
  });
});
