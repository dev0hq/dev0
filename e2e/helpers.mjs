import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const repoRoot = path.resolve(__dirname, '..');

export function escapeRegExp(value) {
  return String(value).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

export function railButtonLocator(page, label) {
  const nav = page.getByRole('navigation', { name: 'Primary modules' });
  const pattern = new RegExp(`^${escapeRegExp(label)}(?:\\s*\\(.*\\))?$`);
  return nav.getByRole('button', { name: pattern });
}

export function workspaceTabLocator(page, label) {
  const tabs = page.getByRole('tablist', { name: 'Database workspace tabs' });
  return tabs.getByRole('tab', { name: new RegExp(`^${escapeRegExp(label)}(?:\\s+\\d+)?$`) });
}

export function readBindingCallIds(filename) {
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

export async function assertNoHorizontalOverflow(page, contextLabel) {
  const metrics = await page.evaluate(() => ({
    scrollWidth: document.documentElement.scrollWidth,
    clientWidth: document.documentElement.clientWidth,
  }));
  expect(
    metrics.scrollWidth,
    `Horizontal overflow detected (${contextLabel}): scrollWidth=${metrics.scrollWidth} > clientWidth=${metrics.clientWidth}`,
  ).toBeLessThanOrEqual(metrics.clientWidth);
}

export async function waitForAppBoot(page) {
  await page.goto('/');
  await expect(page.locator('header.titlebar')).toBeVisible();
  await expect(page.locator('.fatal')).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Primary modules' })).toBeVisible();
}

export async function installMockWailsRuntime(
  page,
  handlersById,
  { fallback = [], passthroughIds = new Set(), enableModules = [] } = {},
) {
  const enableSet = new Set(enableModules);
  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const args = Array.isArray(payload.args?.args) ? payload.args.args : [];
    if (payload.object === 0 && passthroughIds.has(methodId)) {
      if (enableSet.size > 0) {
        const resp = await route.fetch();
        const body = await resp.json();
        if (body && Array.isArray(body.modules)) {
          body.modules = body.modules.map((m) => (m && enableSet.has(m.id) ? { ...m, defaultEnabled: true } : m));
        }
        if (body && body.config) {
          if (Array.isArray(body.config.disabledModules)) {
            body.config.disabledModules = body.config.disabledModules.filter((id) => !enableSet.has(id));
          }
          if (Array.isArray(body.config.enabledModules)) {
            for (const id of enableSet) {
              if (!body.config.enabledModules.includes(id)) {
                body.config.enabledModules.push(id);
              }
            }
          }
        }
        await route.fulfill({ response: resp, json: body });
        return;
      }
      await route.continue();
      return;
    }
    let data = fallback;
    if (payload.object === 0 && handlersById.has(methodId)) {
      const entry = handlersById.get(methodId);
      data = typeof entry === 'function' ? await entry(args, payload) : entry;
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.addInitScript(() => {
    window.wails = { invoke: () => {} };
  });
}

export function attachErrorCollectors(test) {
  /** @type {string[]} */
  let consoleErrors = [];
  /** @type {string[]} */
  let pageErrors = [];

  test.beforeEach(({ page }) => {
    consoleErrors = [];
    pageErrors = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });
    page.on('pageerror', (err) => {
      pageErrors.push(err.message || String(err));
    });
  });

  test.afterEach(() => {
    expect(pageErrors, `Unexpected page errors:\n${pageErrors.join('\n')}`).toEqual([]);
    expect(consoleErrors, `Unexpected console errors:\n${consoleErrors.join('\n')}`).toEqual([]);
  });
}
