import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installDaemonDataPlaneRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(shellIds, 'GetUpdateStatus', { currentVersion: '9.4.0', latestVersion: '9.4.0', available: false, state: 'idle' });
  bind(shellIds, 'SaveConfig', (args) => (args.length > 0 ? args[0] : {}));

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Daemon Data Plane Settings E2E', () => {
  attachErrorCollectors(test);

  test('displays opt-in shared data plane toggle under General & Daemon', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonDataPlaneRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByText('Host shared data plane in dev0d (opt-in)')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'daemon dataplane 1280x720');
  });

  test('surfaces IPC v11 protocol status copy inside Daemon settings', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonDataPlaneRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByText(/IPC v11/).first()).toBeVisible();
  });

  test('keeps daemon ownership toggles enabled when daemon is checked', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonDataPlaneRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    const enableBox = page.getByLabel(/Enable headless dev0d daemon/i);
    if (!(await enableBox.isChecked())) {
      await enableBox.check();
    }
    await expect(page.getByLabel(/Host shared data plane in dev0d/i)).toBeEnabled();
  });

  test('preserves daemon settings layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installDaemonDataPlaneRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await assertNoHorizontalOverflow(page, 'daemon dataplane narrow 1024x680');
  });

  test('switches between Daemon and AI & MCP Hub tabs cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonDataPlaneRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'AI & MCP Hub' }).click();
    await assertNoHorizontalOverflow(page, 'daemon dataplane mcp tab');
    await page.getByRole('tab', { name: 'General & Daemon' }).click();
    await expect(page.getByText('dev0d background daemon')).toBeVisible();
  });
});
