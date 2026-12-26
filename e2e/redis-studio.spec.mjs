import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');

function escapeRegExp(value) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function railButtonLocator(page, label) {
  const nav = page.getByRole('navigation', { name: 'Primary modules' });
  const pattern = new RegExp(`^${escapeRegExp(label)}(?:\\s*\\(.*\\))?$`);
  return nav.getByRole('button', { name: pattern });
}

function readBindingCallIds(filename) {
  const fullPath = path.join(repoRoot, 'frontend', 'bindings', 'github.com', 'dev0hq', 'dev0', 'internal', 'app', filename);
  const src = fs.readFileSync(fullPath, 'utf8');
  const map = new Map();
  const re = /export function (\w+)\([\s\S]*?return \$Call\.ByID\((\d+)/g;
  let match;
  while ((match = re.exec(src)) !== null) {
    map.set(match[1], Number(match[2]));
  }
  return map;
}

async function waitForAppBoot(page) {
  await page.goto('/');
  await expect(page.locator('header.titlebar')).toBeVisible();
  await expect(page.locator('.fatal')).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
}

async function installRedisRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const redisIds = readBindingCallIds('redisapi.ts');

  const conn = {
    id: 'redis-local-1',
    label: 'Local Redis',
    env: 'local',
    host: '127.0.0.1',
    port: 6379,
    db: 0,
    tls: false,
    safeMode: true,
    mode: 'standalone',
  };

  const keys = [
    { key: 'events:orders', type: 'stream', ttl: -1, size: 12 },
    { key: 'session:user:1', type: 'string', ttl: 3600, size: 48 },
  ];

  const streamGroups = [
    { name: 'billing', consumers: 2, pending: 4, lastDeliveredId: '1700000000000-0', lag: 120 },
  ];

  const prefixReport = {
    separator: ':',
    pattern: 'session:*',
    sampledKeys: 120,
    totalDbKeys: 2400,
    scanIterations: 4,
    totalBytes: 24576,
    estimatedTotalBytes: 491520,
    truncated: false,
    nodes: [
      { prefix: 'session:', count: 120, bytes: 24576, percent: 100, children: [] },
    ],
  };

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(shellIds, 'GetEnv', {});
  bind(redisIds, 'ListRedisConnections', [conn]);
  bind(redisIds, 'ListRedisConnectionFolders', {});
  bind(redisIds, 'RedisKeyspaceDBs', [{ db: 0, keys: 2, expires: 1, avgTTL: 3600 }]);
  bind(redisIds, 'RedisScanKeys', { keys, cursor: 0, total: 2 });
  bind(redisIds, 'RedisGetKey', { key: 'events:orders', type: 'stream', ttl: -1, length: 12, value: '' });
  bind(redisIds, 'RedisStreamRange', [
    { id: '1700000000000-0', fields: { orderId: '42', status: 'paid' } },
  ]);
  bind(redisIds, 'RedisStreamGroups', streamGroups);
  bind(redisIds, 'RedisStreamConsumers', [{ name: 'worker-1', pending: 4, idleMs: 12000 }]);
  bind(redisIds, 'RedisAnalyzePrefixMemoryFiltered', prefixReport);
  bind(redisIds, 'RedisAnalyzePrefixMemory', prefixReport);
  bind(redisIds, 'RedisInfo', '# Server\nredis_version:7.4.0\nused_memory_human:1.20M\n');
  bind(redisIds, 'RedisSlowlog', []);
  bind(redisIds, 'RedisDetectModules', []);
  bind(redisIds, 'RedisConsoleHistory', []);
  bind(redisIds, 'RedisMemoryStats', { totalBytes: 24576, sampledKeys: 2, buckets: [] });

  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const data = payload.object === 0 && byId.has(methodId) ? byId.get(methodId) : [];
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.evaluate(() => {
    window.wails = { invoke: () => {} };
  });
}

test.describe('Redis Studio v3 E2E', () => {
  /** @type {string[]} */
  let consoleErrors = [];
  /** @type {string[]} */
  let pageErrors = [];

  test.beforeEach(async ({ page }) => {
    consoleErrors = [];
    pageErrors = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });
    page.on('pageerror', (err) => {
      pageErrors.push(err.message || String(err));
    });
  });

  test.afterEach(async () => {
    expect(pageErrors, `Unexpected page errors:\n${pageErrors.join('\n')}`).toEqual([]);
    expect(consoleErrors, `Unexpected console errors:\n${consoleErrors.join('\n')}`).toEqual([]);
  });

  test('renders Redis toolbar modes and connection selector', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installRedisRuntime(page);

    await railButtonLocator(page, 'Redis').click();
    await expect(page.getByText('Local Redis').first()).toBeVisible();
    const modeTabs = page.getByRole('tablist', { name: 'Redis pane mode' });
    await expect(modeTabs).toBeVisible();
    await expect(modeTabs.getByRole('tab', { name: 'Explorer' })).toBeVisible();
    await expect(modeTabs.getByRole('tab', { name: 'Stats & Slowlog' })).toBeVisible();
    await expect(modeTabs.getByRole('tab', { name: 'Lua & Pipeline' })).toBeVisible();
    await expect(modeTabs.getByRole('tab', { name: 'Memory & Monitor' })).toBeVisible();
  });

  test('switches through Stats & Slowlog and Lua & Pipeline tabs cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installRedisRuntime(page);

    await railButtonLocator(page, 'Redis').click();
    const modeTabs = page.getByRole('tablist', { name: 'Redis pane mode' });

    await modeTabs.getByRole('tab', { name: 'Stats & Slowlog' }).click();
    await expect(page.getByText('Memory Sampling').first()).toBeVisible();
    await expect(page.getByText('2 sampled').first()).toBeVisible();

    await modeTabs.getByRole('tab', { name: 'Lua & Pipeline' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });

  test('exposes filtered prefix memory pattern controls in Memory & Monitor tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installRedisRuntime(page);

    await railButtonLocator(page, 'Redis').click();
    const modeTabs = page.getByRole('tablist', { name: 'Redis pane mode' });
    await modeTabs.getByRole('tab', { name: 'Memory & Monitor' }).click();

    const patternInput = page.getByLabel('Key pattern filter');
    await expect(patternInput).toBeVisible();
    await patternInput.fill('session:*');
    await expect(page.getByLabel('Prefix separator')).toBeVisible();
  });
});
