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

async function installV9Runtime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const svcIds = readBindingCallIds('servicesapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const redisIds = readBindingCallIds('redisapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(shellIds, 'GetUpdateStatus', { currentVersion: '9.0.0', latestVersion: '9.0.0', available: false, state: 'idle' });
  bind(svcIds, 'ListServices', []);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 0);
  bind(dbIds, 'ListDBConnections', [
    { id: 'v9-pg-local', label: 'Local Postgres', engine: 'postgres', env: 'local', host: '127.0.0.1', port: 5432, database: 'app' },
  ]);
  bind(redisIds, 'ListRedisConnections', [
    { id: 'v9-redis-local', label: 'Local Redis', engine: 'redis', mode: 'cluster', env: 'local', host: '127.0.0.1', port: 7000 },
  ]);
  bind(pluginIds, 'ListPlugins', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    enableModules: ['plugins'],
  });
}

test.describe('dev0 v9.0.0 readiness smoke matrix', () => {
  attachErrorCollectors(test);

  test('sweeps core v9 modules (Services, HTTP, Databases, Redis, Logs, Plugins, Settings) with zero overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    for (const label of ['Services', 'HTTP', 'Databases', 'Redis', 'Logs', 'Plugins', 'Settings']) {
      await railButtonLocator(page, label).click();
      await assertNoHorizontalOverflow(page, `v9 ${label} 1280x720`);
    }
  });

  test('supports Command Palette open, filter, and Escape close in v9 shell', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Filter commands').fill('Settings');
    await expect(dialog.getByRole('option').first()).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('keeps shell landmarks intact across dark and light theme switches at 1024x680', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'Appearance' }).click();
    await assertNoHorizontalOverflow(page, 'v9 appearance dark 1024x680');

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await dialog.getByLabel('Filter commands').fill('Theme: Light');
    await dialog.getByRole('option', { name: 'Theme: Light', exact: true }).click();
    await assertNoHorizontalOverflow(page, 'v9 appearance light 1024x680');
  });

  test('preserves HTTP gRPC and Redis Snapshots entry points after navigation cycle', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'HTTP').click();
    await expect(page.getByRole('tab', { name: 'gRPC' })).toBeVisible();
    await railButtonLocator(page, 'Redis').click();
    await expect(page.getByRole('tab', { name: 'Snapshots' })).toBeVisible();
  });

  test('renders v9 daemon shared data plane toggle and IPC v10 copy in Settings', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByText('Host shared data plane in dev0d (opt-in)')).toBeVisible();
    await expect(page.getByText(/IPC v10/).first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v9 daemon settings 1280x720');
  });

  test('exposes Database Analytics tab for pure-Go local file SQL joins', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV9Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('Local Postgres').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await expect(page.getByRole('tab', { name: 'Analytics' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v9 databases analytics 1280x720');
  });
});
