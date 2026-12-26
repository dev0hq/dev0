import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installDaemonSettingsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(shellIds, 'ReadKnownHosts', '');
  bind(shellIds, 'GetUpdateStatus', { currentVersion: '8.0.0', latestVersion: '8.0.0', available: false, state: 'idle' });
  bind(shellIds, 'SaveConfig', (args) => (args.length > 0 ? args[0] : {}));

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Daemon Settings & IPC v7 Ownership E2E', () => {
  attachErrorCollectors(test);

  test('renders dev0d background daemon section on General & Daemon tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonSettingsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByText('dev0d background daemon')).toBeVisible();
    await expect(page.getByText('Enable headless dev0d daemon')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'settings daemon 1280x720');
  });

  test('enables ownership checkboxes only after toggling headless daemon on', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonSettingsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    const enableBox = page.getByLabel(/Enable headless dev0d daemon/i);
    const proxyBox = page.getByLabel(/Own local reverse proxy in dev0d/i);
    const tunnelsBox = page.getByLabel(/Own SSH & devbox tunnels in dev0d/i);

    if (!(await enableBox.isChecked())) {
      await expect(proxyBox).toBeDisabled();
      await enableBox.check();
    }
    await expect(proxyBox).toBeEnabled();
    await expect(tunnelsBox).toBeEnabled();
  });

  test('switches across Settings tabs without layout overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installDaemonSettingsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    for (const tab of ['General & Daemon', 'Appearance', 'Stack & Network', 'Security & Vault', 'AI & MCP Hub']) {
      await page.getByRole('tab', { name: tab }).click();
      await assertNoHorizontalOverflow(page, `settings ${tab} 1280x720`);
    }
  });

  test('keeps daemon settings readable at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installDaemonSettingsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByText('Own scheduled jobs in dev0d')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'settings daemon 1024x680');
  });
});
