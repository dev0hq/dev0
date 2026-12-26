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

async function installHttpRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const httpIds = readBindingCallIds('httpapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');

  const cookies = [
    {
      id: 'ck-1',
      scope: 'default',
      domain: 'api.example.test',
      path: '/',
      name: 'session_id',
      value: '[REDACTED]',
      httpOnly: true,
      secure: true,
      sensitive: true,
    },
  ];

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sitesIds, 'ListSites', []);
  bind(httpIds, 'ListHTTPCollections', [{ id: 'col-1', name: 'Orders API', description: '' }]);
  bind(httpIds, 'ListHTTPSavedRequests', []);
  bind(httpIds, 'ListHTTPHistory', []);
  bind(httpIds, 'ListHTTPEnvironments', []);
  bind(httpIds, 'ListWebhookEvents', []);
  bind(httpIds, 'ListHTTPCookies', cookies);
  bind(httpIds, 'TrafficProxyStatus', { running: false, listenAddr: '127.0.0.1:4800', targetURL: '', count: 0 });
  bind(httpIds, 'ListCapturedTraffic', []);
  bind(httpIds, 'ListRequestTraces', []);
  bind(httpIds, 'GetRequestTraceStatus', { enabled: true });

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

test.describe('HTTP Studio v4 E2E', () => {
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

  test('opens persistent Cookie Jar dialog showing keyring-backed cookies', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installHttpRuntime(page);

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('button', { name: 'Cookies' }).click();
    await expect(page.getByText(/Cookie Jar \(/i)).toBeVisible();
    await expect(page.getByText('stored in the OS keyring')).toBeVisible();
    await expect(page.getByText('session_id')).toBeVisible();
  });

  test('supports REST, GraphQL, WS, and SSE protocol switcher', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installHttpRuntime(page);

    await railButtonLocator(page, 'HTTP').click();
    const protoTabs = page.getByRole('tablist', { name: 'HTTP client protocol' });
    await expect(protoTabs).toBeVisible();
    await protoTabs.getByRole('tab', { name: 'GraphQL' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await protoTabs.getByRole('tab', { name: 'WS' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await protoTabs.getByRole('tab', { name: 'SSE' }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await protoTabs.getByRole('tab', { name: 'REST' }).click();
  });

  test('switches Body mode to Multipart and loads multipart file builder', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installHttpRuntime(page);

    await railButtonLocator(page, 'HTTP').click();
    const methodSel = page.getByLabel('HTTP method');
    await expect(methodSel).toBeVisible();
    await methodSel.click();
    await page.getByRole('option', { name: 'POST' }).click();
    const bodyTab = page.getByRole('tab', { name: 'Body' });
    await expect(bodyTab).toBeEnabled();
    await bodyTab.click();
    await page.getByRole('tab', { name: 'Multipart' }).click();
    await expect(page.getByLabel('Multipart file field name')).toBeVisible();
  });
});
