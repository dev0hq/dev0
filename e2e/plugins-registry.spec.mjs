import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installPluginsRegistryRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(pluginIds, 'ListPlugins', [
    {
      manifest: {
        id: 'duckdb-local',
        name: 'DuckDB Stream',
        version: '1.2.0',
        capabilities: ['db:driver', 'db:driver:stream'],
      },
      approved: true,
      digestOk: true,
      running: true,
      protocolVersion: 8,
    },
  ]);
  bind(pluginIds, 'ListPacksDetailed', { packs: [], errors: [] });
  bind(pluginIds, 'ReloadPacks', { packs: [], errors: [] });
  bind(pluginIds, 'ListRegistryBookmarks', []);
  bind(pluginIds, 'OfficialRegistryPreset', {
    id: 'official-dev0',
    name: 'Official dev0 Registry',
    url: 'https://dev0hq.github.io/plugin-registry/index.json',
    official: true,
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
    enableModules: ['plugins'],
  });
}

test.describe('Plugins & Registry E2E', () => {
  attachErrorCollectors(test);

  test('renders Plugins tablist with Plugins, Packs, and Registry tabs', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    const tablist = page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' });
    await expect(tablist).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Plugins/ })).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Packs/ })).toBeVisible();
    await expect(tablist.getByRole('tab', { name: /Registry/ })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'plugins tabs 1280x720');
  });

  test('switches cleanly across Plugins, Packs, and Registry tabs', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    const tablist = page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' });
    for (const label of [/Packs/, /Registry/, /Plugins/]) {
      await tablist.getByRole('tab', { name: label }).click();
      await assertNoHorizontalOverflow(page, `plugins tab ${label}`);
    }
  });

  test('surfaces mocked approved plugin entry inside Plugins tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await expect(page.getByText('DuckDB Stream').first()).toBeVisible();
  });

  test('keeps Plugins layout clean at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await assertNoHorizontalOverflow(page, 'plugins narrow 1024x680');
  });

  test('keeps shell landmarks visible while browsing Registry tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPluginsRegistryRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' }).getByRole('tab', { name: /Registry/ }).click();
    await expect(page.locator('header.titlebar')).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('displays plugin trust audit drawer and revokes active session token', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const shellIds = readBindingCallIds('shellapi.ts');
    const pluginIds = readBindingCallIds('pluginsapi.ts');
    const revokedIds = [];
    const handlers = new Map();
    const bind = (map, name, val) => {
      const id = map.get(name);
      if (id !== undefined) handlers.set(id, val);
    };
    bind(shellIds, 'GetEnv', {});
    bind(pluginIds, 'ListPlugins', [
      {
        manifest: {
          id: 'duckdb-local',
          name: 'DuckDB Stream',
          version: '1.2.0',
          sha256: 'c'.repeat(64),
          capabilities: ['db:driver', 'db:driver:stream'],
        },
        approved: true,
        approvedAt: '2026-12-30T10:00:00Z',
        digestOk: true,
        running: true,
        pid: 4242,
        protocolVersion: 9,
        features: ['db:driver:stream', 'session-token'],
        sessionToken: {
          tokenId: 'abcdef01-example-0000-0000-003210',
          issuedAt: '2026-12-30T18:00:00Z',
          expiresAt: '2026-12-30T18:05:00Z',
          capabilities: ['db:driver', 'db:driver:stream'],
          revoked: false,
          ttlSeconds: 245,
        },
      },
    ]);
    bind(pluginIds, 'ListPacksDetailed', { packs: [], errors: [] });
    bind(pluginIds, 'ListRegistryBookmarks', []);
    bind(pluginIds, 'OfficialRegistryPreset', {
      id: 'official-dev0',
      name: 'Official dev0 Registry',
      url: 'https://dev0hq.github.io/plugin-registry/index.json',
      official: true,
    });
    bind(pluginIds, 'RevokePluginSessionToken', (args) => {
      revokedIds.push(args[0]);
      return null;
    });

    await installMockWailsRuntime(page, handlers, {
      passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
      enableModules: ['plugins'],
    });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await expect(page.getByText('v9').first()).toBeVisible();
    await page.getByRole('button', { name: /DuckDB Stream.*v9/ }).click();
    await expect(page.getByText('SHA-256 verified')).toBeVisible();
    await expect(page.getByText(/abcdef01…3210/)).toBeVisible();
    await page.getByRole('button', { name: 'Revoke token' }).click();
    expect(revokedIds).toEqual(['duckdb-local']);
  });

  test('verifies registry trust summary and resets TOFU bookmark pin with confirmation', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    const shellIds = readBindingCallIds('shellapi.ts');
    const pluginIds = readBindingCallIds('pluginsapi.ts');
    const calls = [];
    const handlers = new Map();
    const bind = (map, name, val) => {
      const id = map.get(name);
      if (id !== undefined) handlers.set(id, val);
    };
    bind(shellIds, 'GetEnv', {});
    bind(pluginIds, 'ListPlugins', []);
    bind(pluginIds, 'ListPacksDetailed', { packs: [], errors: [] });
    bind(pluginIds, 'ListRegistryBookmarks', [
      {
        id: 'bm-team',
        name: 'Team Registry',
        url: 'https://team.example.test/index.json',
        publicKey: 'd'.repeat(64),
      },
    ]);
    bind(pluginIds, 'OfficialRegistryPreset', {
      id: 'official-dev0',
      name: 'Official dev0 Registry',
      url: 'https://dev0hq.github.io/plugin-registry/index.json',
      official: true,
    });
    bind(pluginIds, 'CheckRegistryUpdatesVerified', (args) => {
      calls.push({ name: 'CheckRegistryUpdatesVerified', req: args[0] });
      return {
        trust: {
          mode: 'ed25519-tofu',
          keyFingerprint: 'sha256:0123456789abcdef',
          tofuFirstSeen: true,
          cosignRekorIndex: 777,
          verifiedAt: '2026-12-30T18:10:00Z',
        },
        entries: [],
      };
    });
    bind(pluginIds, 'ClearRegistryBookmarkPin', (args) => {
      calls.push({ name: 'ClearRegistryBookmarkPin', id: args[0] });
      return null;
    });

    await installMockWailsRuntime(page, handlers, {
      passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
      enableModules: ['plugins'],
    });
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Plugins').click();
    await page.getByRole('tablist', { name: 'Plugins, packs, and registry tabs' }).getByRole('tab', { name: /Registry/ }).click();
    await page.getByLabel('Signature verification mode').click();
    await page.getByRole('option', { name: 'Ed25519 only' }).click();
    await page.getByRole('button', { name: 'Team Registry', exact: true }).click();

    await expect(page.getByText('ed25519-tofu')).toBeVisible();
    await expect(page.getByText('TOFU first-seen')).toBeVisible();
    await expect(page.getByText('sha256:0123456789abcdef')).toBeVisible();
    expect(calls[0]).toMatchObject({ name: 'CheckRegistryUpdatesVerified', req: { mode: 'ed25519' } });

    await page.getByRole('button', { name: 'Reset TOFU pin for Team Registry' }).click();
    await expect(page.getByText(/Reset TOFU pin for "Team Registry"/)).toBeVisible();
    await page.getByRole('button', { name: 'Reset pin' }).click();
    expect(calls[1]).toEqual({ name: 'ClearRegistryBookmarkPin', id: 'bm-team' });
  });
});
