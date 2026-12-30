import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installWorkspacesRuntime(page, { withSite = true } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const wsIds = readBindingCallIds('workspacesapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(
    sitesIds,
    'ListSites',
    withSite
      ? [
          {
            name: 'shop',
            domain: 'shop.test',
            path: 'C:\\www\\shop',
            runtime: 'php',
            tlsEnabled: true,
          },
        ]
      : [],
  );
  bind(wsIds, 'ActiveWorkspace', '');
  bind(wsIds, 'ListWorkspaceOverlays', []);
  bind(wsIds, 'GetWorkspaceVaultStatus', {
    path: 'C:\\www\\shop',
    vaultExists: false,
    unsealedKeys: [],
  });
  bind(wsIds, 'InspectWorkspace', {
    path: 'C:\\www\\shop',
    hasManifest: false,
    hasLockfile: false,
    trusted: false,
    manifest: null,
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Workspaces & Vault E2E', () => {
  attachErrorCollectors(test);

  test('renders Workspaces rail and filter input without overflow at 1280x720', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.getByLabel('Filter workspaces or enter folder path')).toBeVisible();
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'workspaces 1280x720');
  });

  test('displays discovered local site entry in the workspace listbox', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page, { withSite: true });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toContainText('shop.test');
    await assertNoHorizontalOverflow(page, 'workspaces site entry');
  });

  test('filters discovered workspaces via search input', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page, { withSite: true });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    const input = page.getByLabel('Filter workspaces or enter folder path');
    await input.fill('nonexistent-workspace');
    await expect(page.locator('.fatal')).toHaveCount(0);
    await input.fill('');
    await expect(page.getByRole('listbox', { name: 'Discovered and recent workspaces' })).toContainText('shop.test');
  });

  test('preserves Workspaces layout at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await assertNoHorizontalOverflow(page, 'workspaces narrow 1024x680');
  });

  test('keeps shell landmarks intact when switching between Workspaces and Sites', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorkspacesRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await railButtonLocator(page, 'Sites').click();
    await expect(page.locator('main.main')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'workspaces to sites');
  });

  test('previews team bundle field drift and imports selectively with conflict policy', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const shellIds = readBindingCallIds('shellapi.ts');
    const sitesIds = readBindingCallIds('sitesapi.ts');
    const wsIds = readBindingCallIds('workspacesapi.ts');
    const recorded = [];
    const handlers = new Map();
    const bind = (map, name, val) => {
      const id = map.get(name);
      if (id !== undefined) handlers.set(id, val);
    };
    bind(shellIds, 'GetEnv', {});
    bind(sitesIds, 'ListSites', [
      { name: 'shop', domain: 'shop.test', path: 'C:\\www\\shop', runtime: 'php', tlsEnabled: true },
    ]);
    bind(wsIds, 'ActiveWorkspace', '');
    bind(wsIds, 'ListWorkspaceOverlays', []);
    bind(wsIds, 'GetWorkspaceVaultStatus', { path: 'C:\\www\\shop', vaultExists: true, unsealedKeys: [] });
    bind(wsIds, 'InspectWorkspace', {
      path: 'C:\\www\\shop',
      hasManifest: true,
      hasLockfile: false,
      vaultExists: true,
      vaultSizeBytes: 128,
      trust: { trusted: true, approvedSha256: 'a'.repeat(64) },
      manifest: { name: 'shop', domain: 'shop.test' },
    });
    bind(wsIds, 'PreviewDev0Bundle', {
      name: 'team-pack',
      digestSha256: 'b'.repeat(64),
      created: 1,
      updated: 1,
      unchanged: 0,
      workspaceQueries: 1,
      items: [
        { section: 'db', id: 'bundle-db-1', label: 'Primary DB', action: 'update', changes: ['folder', 'env'] },
        { section: 'redis', id: 'bundle-redis-1', label: 'Cache', action: 'create' },
        { section: 'workspace', id: 'bundle-workspace', label: 'shop', action: 'drift', changes: ['domain'] },
      ],
    });
    bind(wsIds, 'ImportDev0BundleWithOptions', (args) => {
      recorded.push({ name: 'ImportDev0BundleWithOptions', args });
      return {
        name: 'team-pack',
        digestSha256: 'b'.repeat(64),
        importedDb: 0,
        importedRedis: 1,
        importedSsh: 0,
        importedQueries: 0,
        importedHttp: 0,
        created: 1,
        updated: 0,
        unchanged: 0,
        skipped: 1,
      };
    });
    await installMockWailsRuntime(page, handlers, {
      passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await page.getByRole('button', { name: 'Bundle' }).click();
    await page.getByRole('tab', { name: 'Import' }).click();
    await page.locator('#bundle-in-path').fill('/tmp/team.dev0.bundle');
    await page.locator('#bundle-sha').fill('b'.repeat(64));
    await page.getByRole('button', { name: 'Preview diff' }).click();

    await expect(page.getByText('folder', { exact: true })).toBeVisible();
    await expect(page.getByText('domain', { exact: true })).toBeVisible();
    await page.getByLabel('Bundle conflict policy').click();
    await page.getByRole('option', { name: 'Keep both' }).click();
    await page.getByLabel('Include db Primary DB').uncheck();
    await page.getByRole('button', { name: /Verify & import/ }).click();

    await expect(page.getByText(/1 skipped/)).toBeVisible();
    expect(recorded.length).toBe(1);
    expect(recorded[0].args[2]).toEqual({ conflictPolicy: 'keep_both', onlyIds: ['bundle-redis-1'] });
  });

  test('applies vault diff with conflict policy and selected keys', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const shellIds = readBindingCallIds('shellapi.ts');
    const sitesIds = readBindingCallIds('sitesapi.ts');
    const wsIds = readBindingCallIds('workspacesapi.ts');
    const recorded = [];
    const handlers = new Map();
    const bind = (map, name, val) => {
      const id = map.get(name);
      if (id !== undefined) handlers.set(id, val);
    };
    bind(shellIds, 'GetEnv', {});
    bind(sitesIds, 'ListSites', [
      { name: 'shop', domain: 'shop.test', path: 'C:\\www\\shop', runtime: 'php', tlsEnabled: true },
    ]);
    bind(wsIds, 'ActiveWorkspace', '');
    bind(wsIds, 'ListWorkspaceOverlays', []);
    bind(wsIds, 'GetWorkspaceVaultStatus', {
      path: 'C:\\www\\shop',
      vaultExists: true,
      sizeBytes: 256,
      unsealedKeys: ['LOCAL_ONLY', 'KEY_A'],
    });
    bind(wsIds, 'InspectWorkspace', {
      path: 'C:\\www\\shop',
      hasManifest: true,
      hasLockfile: false,
      vaultExists: true,
      vaultSizeBytes: 256,
      trust: { trusted: true, approvedSha256: 'a'.repeat(64) },
      manifest: { name: 'shop', domain: 'shop.test' },
    });
    bind(wsIds, 'DiffWorkspaceVault', {
      path: 'C:\\www\\shop',
      added: ['NEW_KEY'],
      changed: ['KEY_A'],
      removed: ['LOCAL_ONLY'],
      unchanged: [],
    });
    bind(wsIds, 'UnsealWorkspaceVaultWithOptions', (args) => {
      recorded.push({ name: 'UnsealWorkspaceVaultWithOptions', args });
      return { path: 'C:\\www\\shop', vaultPath: '', secretCount: 2, keys: ['LOCAL_ONLY', 'NEW_KEY'], storedInRing: true };
    });
    await installMockWailsRuntime(page, handlers, {
      passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Workspaces').click();
    await page.getByRole('listbox', { name: 'Discovered and recent workspaces' }).getByText('shop.test').click();
    await page.getByRole('button', { name: 'More workspace actions' }).click();
    await page.getByRole('menuitem', { name: /Vault \(\.dev0\.vault\)/ }).click();
    await page.getByRole('tab', { name: 'Diff' }).click();
    await page.locator('#ws-vault-diff-pass').fill('super-secret-passphrase');
    await page.getByRole('button', { name: 'Compare against Keyring' }).click();

    await expect(page.getByText('Added (1)')).toBeVisible();
    await expect(page.getByText('Changed (1)')).toBeVisible();
    await page.getByLabel('Vault conflict policy').click();
    await page.getByRole('option', { name: 'Keep local values' }).click();
    await page.getByRole('checkbox', { name: 'KEY_A' }).uncheck();
    await page.getByRole('button', { name: 'Apply to Keyring' }).click();

    expect(recorded.length).toBe(1);
    expect(recorded[0].args[2]).toEqual({ conflictPolicy: 'keep_local', keepRemoved: true, selectedKeys: ['NEW_KEY'] });
  });
});
