import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installSshRuntime(page, { hosts = [] } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sshIds, 'ListSSHHosts', hosts);
  bind(sshIds, 'ListSSHTunnels', []);
  bind(sshIds, 'ListSSHSnippets', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

const SAMPLE_HOSTS = [
  {
    id: 'ssh-prod-1',
    label: 'Prod Web 1',
    group: 'Production',
    host: '203.0.113.10',
    port: 22,
    user: 'deploy',
    authMethod: 'key',
  },
];

test.describe('SSH Hosts & Sessions E2E', () => {
  attachErrorCollectors(test);

  test('renders SSH saved sessions sidebar and filter input without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSshRuntime(page, { hosts: SAMPLE_HOSTS });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'SSH').click();
    await expect(page.getByRole('complementary', { name: 'Saved SSH sessions' })).toBeVisible();
    await expect(page.getByLabel('Filter saved SSH sessions')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'ssh 1280x720');
  });

  test('lists mock SSH host inside sidebar', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSshRuntime(page, { hosts: SAMPLE_HOSTS });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'SSH').click();
    await expect(page.getByRole('complementary', { name: 'Saved SSH sessions' })).toContainText('Prod Web 1');
  });

  test('filters SSH hosts and clears filter cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSshRuntime(page, { hosts: SAMPLE_HOSTS });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'SSH').click();
    const filter = page.getByLabel('Filter saved SSH sessions');
    await filter.fill('missing-host');
    await expect(page.locator('.fatal')).toHaveCount(0);
    const clearBtn = page.getByLabel('Clear session filter');
    if (await clearBtn.isVisible()) {
      await clearBtn.click();
    } else {
      await filter.fill('');
    }
    await expect(page.getByRole('complementary', { name: 'Saved SSH sessions' })).toContainText('Prod Web 1');
  });

  test('preserves SSH layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installSshRuntime(page, { hosts: SAMPLE_HOSTS });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'SSH').click();
    await assertNoHorizontalOverflow(page, 'ssh narrow 1024x680');
  });

  test('handles empty SSH host list cleanly with landmarks intact', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installSshRuntime(page, { hosts: [] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'SSH').click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'ssh empty 1280x720');
  });
});
