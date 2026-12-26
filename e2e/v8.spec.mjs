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

async function assertNoHorizontalOverflow(page, contextLabel) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected (${contextLabel}): scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
}

async function waitForAppBoot(page) {
  await page.goto('/');
  await expect(page.locator('header.titlebar')).toBeVisible();
  await expect(page.locator('.fatal')).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
}

async function installV8Runtime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const svcIds = readBindingCallIds('servicesapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const redisIds = readBindingCallIds('redisapi.ts');

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetUpdateStatus', { current: '8.0.0', latest: '8.0.0', available: false, status: 'idle', state: 'idle' });
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(svcIds, 'ListServices', []);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 0);
  bind(dbIds, 'ListDBConnections', [
    { id: 'v8-pg-local', label: 'Local Postgres', engine: 'postgres', env: 'local', host: '127.0.0.1', port: 5432, database: 'app' },
  ]);
  bind(redisIds, 'ListRedisConnections', [
    { id: 'v8-redis-local', label: 'Local Redis', engine: 'redis', mode: 'cluster', env: 'local', host: '127.0.0.1', port: 7000 },
  ]);

  const bootstrapId = shellIds.get('Bootstrap');

  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    if (payload.object === 0 && methodId === bootstrapId) {
      await route.continue();
      return;
    }
    const data = payload.object === 0 && byId.has(methodId) ? byId.get(methodId) : [];
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.addInitScript(() => {
    window.wails = { invoke: () => {} };
  });
}

test.describe('dev0 v8.0.0 flagship smoke matrix', () => {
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

  test('boots cleanly and switches across HTTP, Database, and Redis studios without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV8Runtime(page);
    await waitForAppBoot(page);

    for (const label of ['HTTP', 'Databases', 'Redis']) {
      await railButtonLocator(page, label).click();
      await assertNoHorizontalOverflow(page, `v8 ${label} 1280x720`);
    }
  });

  test('opens Command Palette and filters v8 workbench actions with Escape close', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV8Runtime(page);
    await waitForAppBoot(page);

    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Filter commands').fill('Theme');
    await expect(dialog.getByRole('option').first()).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('renders Settings and preserves clean layout in dark and light themes at 1024x680', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installV8Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Settings').click();
    await expect(page.getByRole('tab', { name: 'Appearance' })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v8 settings dark 1024x680');

    await page.getByRole('tab', { name: 'Appearance' }).click();
    await page.getByRole('button', { name: 'Light' }).click().catch(async () => {
      await page.getByRole('button', { name: 'Open command palette' }).click();
      const dialog = page.getByRole('dialog', { name: 'Command palette' });
      await dialog.getByLabel('Filter commands').fill('Theme: Light');
      await dialog.getByRole('option', { name: 'Theme: Light', exact: true }).click();
    });
    await assertNoHorizontalOverflow(page, 'v8 settings light 1024x680');
  });

  test('keeps shell navigation landmark and statusbar accessible after module sweep', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV8Runtime(page);
    await waitForAppBoot(page);

    await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
    await expect(page.locator('footer.statusbar')).toBeVisible();
    await railButtonLocator(page, 'Services').click();
    await assertNoHorizontalOverflow(page, 'v8 services 1280x720');
  });
});
