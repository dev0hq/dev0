import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installTerminalRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const termIds = readBindingCallIds('terminalapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(termIds, 'ListShells', [{ id: 'pwsh', label: 'PowerShell', path: 'pwsh.exe' }]);
  bind(termIds, 'ListDaemonPTYSessions', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Terminal Workspace E2E', () => {
  attachErrorCollectors(test);

  test('renders Terminal toolbar and command input at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installTerminalRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Terminal').click();
    await page.getByRole('tab', { name: 'Runner' }).click();
    await expect(page.getByLabel('Command to execute')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'terminal 1280x720');
  });

  test('exposes split pane toolbar controls cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installTerminalRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Terminal').click();
    await expect(page.getByRole('button', { name: 'Split right' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Split down' })).toBeVisible();
  });

  test('accepts command text entry without throwing runtime errors', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installTerminalRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Terminal').click();
    await page.getByRole('tab', { name: 'Runner' }).click();
    const input = page.getByLabel('Command to execute');
    await input.fill('git status');
    await expect(input).toHaveValue('git status');
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('preserves Terminal layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installTerminalRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Terminal').click();
    await assertNoHorizontalOverflow(page, 'terminal narrow 1024x680');
  });

  test('keeps shell chrome visible while navigating to and from Terminal', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installTerminalRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Terminal').click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await railButtonLocator(page, 'Services').click();
    await expect(page.locator('main.main')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'terminal return services');
  });
});
