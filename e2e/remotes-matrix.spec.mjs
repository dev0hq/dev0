import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installRemotesRuntime(page, { devboxes = [] } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const remotesIds = readBindingCallIds('remotesapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sshIds, 'ListSSHHosts', []);
  bind(remotesIds, 'ListRemotes', devboxes.map((d) => d.devbox));
  bind(remotesIds, 'ListRemotesWithTrust', devboxes);
  bind(remotesIds, 'ListActiveTunneledEndpoints', []);
  bind(remotesIds, 'ListRemoteLogStreams', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

const SAMPLE_DEVBOX = {
  devbox: {
    id: 'staging-web',
    name: 'Staging Web',
    host: 'staging.example.test',
    port: 22,
    user: 'deploy',
    env: 'staging',
    supervisor: 'systemd',
    services: ['nginx', 'php-fpm'],
    tunnels: [{ name: 'pg', bindAddr: '127.0.0.1', localPort: 15432, remoteHost: '127.0.0.1', remotePort: 5432 }],
  },
  trust: {
    id: 'staging-web',
    trusted: false,
    reason: 'devbox is not yet trusted',
    currentSha256: 'a'.repeat(64),
  },
  activeTunnels: [],
};

test.describe('Remotes Devbox Matrix E2E', () => {
  attachErrorCollectors(test);

  test('renders Remotes empty state and single main landmark cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRemotesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Remotes').click();
    await expect(page.locator('main')).toHaveCount(1);
    await expect(page.getByRole('button', { name: 'New devbox' }).first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'remotes empty 1280x720');
  });

  test('lists mock devbox entry and updates count in toolbar', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRemotesRuntime(page, { devboxes: [SAMPLE_DEVBOX] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Remotes').click();
    await expect(page.getByText('1 devbox')).toBeVisible();
    await expect(page.getByText('Staging Web').first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'remotes populated 1280x720');
  });

  test('filters remote devboxes via sidebar search input', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRemotesRuntime(page, { devboxes: [SAMPLE_DEVBOX] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Remotes').click();
    const filter = page.getByLabel('Filter devboxes');
    await expect(filter).toBeVisible();
    await filter.fill('no-such-box');
    await expect(page.locator('.fatal')).toHaveCount(0);
    await filter.fill('staging');
    await expect(page.getByText('Staging Web').first()).toBeVisible();
  });

  test('exposes Sync action button alongside New devbox toolbar action', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRemotesRuntime(page, { devboxes: [SAMPLE_DEVBOX] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Remotes').click();
    await expect(page.getByRole('button', { name: 'Sync' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'New devbox' }).first()).toBeVisible();
  });

  test('preserves Remotes layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installRemotesRuntime(page, { devboxes: [SAMPLE_DEVBOX] });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Remotes').click();
    await assertNoHorizontalOverflow(page, 'remotes narrow 1024x680');
  });
});
