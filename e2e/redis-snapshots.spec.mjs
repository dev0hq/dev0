import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
} from './helpers.mjs';

async function installRedisSnapshotsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const redisIds = readBindingCallIds('redisapi.ts');

  const conn = {
    id: 'redis-cluster-1',
    label: 'Cluster Redis',
    env: 'local',
    host: '127.0.0.1',
    port: 7000,
    db: 0,
    tls: false,
    safeMode: true,
    mode: 'cluster',
  };

  const snapJSONL =
    '{"format":"dev0-redis-snapshot/v1","key":"user:1","type":"string","ttlMs":60000,"valuePreview":"alice","valueHash":"a1b2c3d4"}\n';

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(redisIds, 'ListRedisConnections', [conn]);
  bind(redisIds, 'ListRedisConnectionFolders', {});
  bind(redisIds, 'RedisKeyspaceDBs', [{ db: 0, keys: 1, expires: 1, avgTTL: 60000 }]);
  bind(redisIds, 'RedisScanKeys', { keys: [{ key: 'user:1', type: 'string', ttl: 60, size: 12 }], cursor: 0, total: 1 });
  bind(redisIds, 'RedisListClusterMasterAddrs', ['127.0.0.1:7000', '127.0.0.1:7001']);
  bind(redisIds, 'RedisCaptureKeyspaceSnapshot', {
    connId: conn.id,
    mode: 'cluster',
    format: 'dev0-redis-snapshot/v1',
    capturedAt: '2026-12-26T12:00:00Z',
    keyCount: 1,
    jsonl: snapJSONL,
  });
  bind(redisIds, 'RedisDiffKeyspaceSnapshots', {
    added: 1,
    removed: 0,
    changed: 0,
    unchangedCount: 1,
    summary: '+1 added · -0 removed · ~0 changed · 1 unchanged',
    entries: [{ key: 'cart:2', change: 'added', typeAfter: 'hash', ttlAfter: 30000 }],
  });
  bind(redisIds, 'RedisInfo', '# Server\nredis_version:7.4.0\n');
  bind(redisIds, 'RedisSlowlog', []);
  bind(redisIds, 'RedisDetectModules', []);

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Redis Snapshots & Shard Monitor E2E', () => {
  attachErrorCollectors(test);

  test('renders Snapshots tab with capture, diff, and shard monitor controls', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRedisSnapshotsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Redis').click();
    const modeTabs = page.getByRole('tablist', { name: 'Redis pane mode' });
    await modeTabs.getByRole('tab', { name: 'Snapshots' }).click();

    await expect(page.getByRole('button', { name: 'Capture A' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Capture B' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Shards' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Monitor Shard' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'redis snapshots 1280x720');
  });

  test('captures baseline and candidate snapshots and enables Diff action', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRedisSnapshotsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Redis').click();
    await page.getByRole('tablist', { name: 'Redis pane mode' }).getByRole('tab', { name: 'Snapshots' }).click();

    await page.getByRole('button', { name: 'Capture A' }).click();
    await page.getByRole('button', { name: 'Capture B' }).click();
    const diffBtn = page.getByRole('button', { name: 'Diff', exact: true });
    await expect(diffBtn).toBeEnabled();
    await diffBtn.click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('shows Ignore TTL drift toggle and Save/Load snapshot controls', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installRedisSnapshotsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Redis').click();
    await page.getByRole('tablist', { name: 'Redis pane mode' }).getByRole('tab', { name: 'Snapshots' }).click();

    await expect(page.getByText('Ignore TTL drift')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Load A' })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Load B' })).toBeVisible();
  });

  test('keeps Snapshots pane free of horizontal overflow at 1024x680', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installRedisSnapshotsRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Redis').click();
    await page.getByRole('tablist', { name: 'Redis pane mode' }).getByRole('tab', { name: 'Snapshots' }).click();
    await assertNoHorizontalOverflow(page, 'redis snapshots 1024x680');
  });
});
