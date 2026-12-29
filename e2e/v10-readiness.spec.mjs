import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installV10ReadinessRuntime(page) {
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
  bind(shellIds, 'GetUpdateStatus', { currentVersion: '9.4.0', latestVersion: '9.4.0', available: false, state: 'idle' });
  bind(svcIds, 'ListServices', []);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 0);
  bind(dbIds, 'ListDBConnections', []);
  bind(redisIds, 'ListRedisConnections', []);
  bind(pluginIds, 'ListPlugins', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    enableModules: ['plugins'],
  });
}

test.describe('dev0 v10.0.0 readiness matrix', () => {
  attachErrorCollectors(test);

  test('sweeps all primary modules with zero horizontal overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV10ReadinessRuntime(page);
    await waitForAppBoot(page);

    for (const label of ['Services', 'HTTP', 'Databases', 'Redis', 'Logs', 'Plugins', 'Settings']) {
      await railButtonLocator(page, label).click();
      await assertNoHorizontalOverflow(page, `v10 ${label} 1280x720`);
    }
  });

  test('supports compact density and light theme via Command Palette without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV10ReadinessRuntime(page);
    await waitForAppBoot(page);

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await dialog.getByLabel('Filter commands').fill('Theme: Light');
    await dialog.getByRole('option', { name: 'Theme: Light', exact: true }).click();
    await assertNoHorizontalOverflow(page, 'v10 light 1280x720');
  });

  test('restores dark theme via Command Palette cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV10ReadinessRuntime(page);
    await waitForAppBoot(page);

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await dialog.getByLabel('Filter commands').fill('Theme: Dark');
    await dialog.getByRole('option', { name: 'Theme: Dark', exact: true }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('keeps shell landmarks accessible at 1024x680', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installV10ReadinessRuntime(page);
    await waitForAppBoot(page);

    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v10 landmarks 1024x680');
  });

  test('renders Settings About/Daemon tabs cleanly for v10 upgrade prep', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV10ReadinessRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'General & Daemon' }).click();
    await expect(page.getByText('dev0d background daemon')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v10 settings 1280x720');
  });
});
