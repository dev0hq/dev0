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

async function installUpdaterRuntime(page, { signed = true, available = false, error = '' } = {}) {
  const shellIds = readBindingCallIds('shellapi.ts');
  let checkCount = 0;

  const statusPayload = {
    currentVersion: '7.0.0',
    latestVersion: available ? '7.4.0' : '7.0.0',
    available,
    signed,
    state: error ? 'error' : available ? 'available' : 'idle',
    error,
  };

  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const args = Array.isArray(payload.args?.args) ? payload.args.args : [];
    let data = [];
    if (payload.object === 0 && methodId === shellIds.get('GetEnv')) {
      data = {};
    } else if (payload.object === 0 && methodId === shellIds.get('GetSecretsHealth')) {
      data = 'Windows Credential Manager';
    } else if (payload.object === 0 && methodId === shellIds.get('GetUpdateStatus')) {
      data = statusPayload;
    } else if (payload.object === 0 && methodId === shellIds.get('CheckForUpdates')) {
      checkCount += 1;
      data = { ...statusPayload, available: true, latestVersion: '7.4.0', state: 'available' };
    } else if (payload.object === 0 && methodId === shellIds.get('SaveConfig') && args.length > 0) {
      data = args[0];
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.evaluate(() => {
    window.wails = { invoke: () => {} };
  });

  return { getCheckCount: () => checkCount };
}

test.describe('Updater & Settings General E2E', () => {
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

  test('displays Ed25519 trust badge and checks for updates', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    const runtime = await installUpdaterRuntime(page, { signed: true, available: false });

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'General & Daemon' }).click();
    await expect(page.getByRole('heading', { name: /Updates & notifications/i })).toBeVisible();
    await expect(page.getByText('Signed (Ed25519)')).toBeVisible();

    await page.getByRole('button', { name: 'Check for updates' }).click();
    await expect.poll(() => runtime.getCheckCount()).toBe(1);
    await expect(page.getByRole('button', { name: /Install v7\.4\.0/i })).toBeVisible();
  });

  test('surfaces unsigned checksum-only badge and updater error message', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installUpdaterRuntime(page, {
      signed: false,
      available: false,
      error: 'Signature verification failed: missing Ed25519 public key',
    });

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'General & Daemon' }).click();
    await expect(page.getByText('Unsigned (checksum only)')).toBeVisible();
    await expect(page.getByText('Signature verification failed: missing Ed25519 public key')).toBeVisible();
  });

  test('renders About metadata, auto-check toggle, and global hotkey field', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installUpdaterRuntime(page, { signed: true, available: false });

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'General & Daemon' }).click();

    await expect(page.getByText('Check for updates on launch')).toBeVisible();
    await expect(page.getByLabel('Global hotkey')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'About dev0' })).toBeVisible();
    await expect(page.getByText('Secrets store')).toBeVisible();
    await expect(page.getByText('Windows Credential Manager')).toBeVisible();
  });
});
