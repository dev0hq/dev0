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

async function installPlanDriftRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const conn = {
    id: 'drift-sqlite-1',
    label: 'local-sqlite-drift',
    engine: 'sqlite',
    host: '',
    port: 0,
    databaseName: 'app.db',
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
  bind(dbIds, 'ListDBDatabases', [{ name: 'main', tableCount: 1, sizeBytes: 4096, isSystem: false }]);
  bind(dbIds, 'ListDBObjects', [{ name: 'users', kind: 'table', schema: 'main', rowCount: 100 }]);
  bind(dbIds, 'ListDBTables', ['users']);
  bind(dbIds, 'ListDBSavedQueries', []);
  bind(dbIds, 'ListDBQueryHistory', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'ListPlanDriftSnapshots', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Database Plan Drift E2E', () => {
  attachErrorCollectors(test);

  test('opens Diff workspace tab for SQLite connection without errors', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDriftRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-sqlite-drift').first().click();
    await workspaceTabLocator(page, 'Diff').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'plan drift diff 1280x720');
  });

  test('keeps Diff tab intact across round-trip with Query tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDriftRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-sqlite-drift').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await workspaceTabLocator(page, 'Diff').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('renders Database connection tree cleanly for plan drift host', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDriftRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await expect(page.getByText('local-sqlite-drift').first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'plan drift tree 1280x720');
  });

  test('keeps Plan Drift layout overflow-free at 1024x680', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installPlanDriftRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-sqlite-drift').first().click();
    await workspaceTabLocator(page, 'Diff').click();
    await assertNoHorizontalOverflow(page, 'plan drift narrow 1024x680');
  });

  test('preserves navigation landmarks after inspecting Diff tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDriftRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-sqlite-drift').first().click();
    await workspaceTabLocator(page, 'Diff').click();
    await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
  });
});
