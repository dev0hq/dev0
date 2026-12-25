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

async function runPaletteCommand(page, label) {
  await page.getByRole('button', { name: 'Open command palette' }).click();
  const dialog = page.getByRole('dialog', { name: 'Command palette' });
  await expect(dialog).toBeVisible();
  await dialog.getByLabel('Filter commands').fill(label);
  const option = dialog.getByRole('option', { name: label, exact: true });
  await expect(option).toBeVisible();
  await option.click();
  await expect(dialog).toBeHidden();
}

async function installV7Runtime(page) {
  const svcIds = readBindingCallIds('servicesapi.ts');
  const logsIds = readBindingCallIds('logsapi.ts');
  const shellIds = readBindingCallIds('shellapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const wsIds = readBindingCallIds('workspacesapi.ts');

  const presets = [
    { id: 'preset-err', name: 'Errors Only', source: 'nginx', level: 'error', minLevel: false, search: '502' },
  ];

  const sparklines = {
    'site:billing.test': {
      nodeId: 'site:billing.test',
      samples: [
        { ts: '2026-12-25T10:00:00Z', latencyMs: 12, status: 'running', errors: 0 },
        { ts: '2026-12-25T10:01:00Z', latencyMs: 18, status: 'running', errors: 0 },
        { ts: '2026-12-25T10:02:00Z', latencyMs: 14, status: 'running', errors: 0 },
      ],
    },
    'wt:feat-checkout.billing.test': {
      nodeId: 'wt:feat-checkout.billing.test',
      samples: [
        { ts: '2026-12-25T10:00:00Z', latencyMs: 22, status: 'running', errors: 0 },
        { ts: '2026-12-25T10:01:00Z', latencyMs: 20, status: 'running', errors: 0 },
      ],
    },
  };

  const topology = {
    generatedAt: '2026-12-25T10:02:00Z',
    windowSec: 300,
    worktreeCount: 1,
    nodes: [
      { id: 'site:billing.test', kind: 'site', label: 'billing.test', status: 'running', port: 443, detail: 'PHP 8.3 · TLS' },
      { id: 'wt:feat-checkout.billing.test', kind: 'worktree', label: 'feat-checkout.billing.test', status: 'running', port: 443, detail: 'feat/checkout · wt' },
      { id: 'proxy:native', kind: 'proxy', label: 'dev0 proxy', status: 'running', port: 443, latencyMs: 1, detail: 'native' },
    ],
    edges: [
      { id: 'e1', from: 'site:billing.test', to: 'proxy:native', label: 'HTTPS', kind: 'routes', active: true },
      { id: 'e2', from: 'wt:feat-checkout.billing.test', to: 'proxy:native', label: 'HTTPS', kind: 'routes', active: true },
    ],
    conflicts: [],
    sparklines,
  };

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(svcIds, 'ListServices', [
    { id: 'mailpit', name: 'Mailpit', category: 'email', installed: true, running: true, ports: [8025, 1025], conflictPorts: [] },
  ]);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 3);
  bind(svcIds, 'GetStackTopology', topology);
  bind(svcIds, 'GetStackTopologySparklines', topology);
  bind(sitesIds, 'ListSites', []);
  bind(sitesIds, 'ListWorktreeStacks', []);
  bind(logsIds, 'ListLogFiles', []);
  bind(logsIds, 'ListLogFilterPresets', presets);
  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetUpdateStatus', { current: '7.0.0', latest: '7.0.0', available: false, status: 'idle', state: 'idle' });
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(wsIds, 'ActiveWorkspace', '');

  const savePresetId = logsIds.get('SaveLogFilterPreset');
  const deletePresetId = logsIds.get('DeleteLogFilterPreset');
  const listPresetsId = logsIds.get('ListLogFilterPresets');
  const saveConfigId = shellIds.get('SaveConfig');
  const bootstrapId = shellIds.get('Bootstrap');

  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const args = Array.isArray(payload.args?.args) ? payload.args.args : [];
    if (payload.object === 0 && methodId === bootstrapId) {
      const resp = await route.fetch();
      const boot = await resp.json();
      boot.mailpitUnread = 3;
      if (boot.moduleData?.services && typeof boot.moduleData.services === 'object') {
        boot.moduleData.services.mailpitUnread = 3;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(boot) });
      return;
    }
    let data = [];
    if (payload.object === 0 && methodId === saveConfigId && args.length > 0) {
      data = args[0];
    } else if (payload.object === 0 && methodId === listPresetsId) {
      data = [...presets];
    } else if (payload.object === 0 && methodId === savePresetId && args[0]) {
      const saved = { ...args[0], id: args[0].id || `preset-${presets.length + 1}` };
      presets.push(saved);
      data = saved;
    } else if (payload.object === 0 && methodId === deletePresetId && args[0]) {
      const idx = presets.findIndex((p) => p.id === args[0]);
      if (idx >= 0) presets.splice(idx, 1);
      data = null;
    } else if (payload.object === 0 && byId.has(methodId)) {
      data = byId.get(methodId);
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.addInitScript(() => {
    window.wails = { invoke: () => {} };
  });
}

test.describe('dev0 v7.0.0 smoke matrix', () => {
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

  test('renders Stack Topology v7 worktree nodes, filter badge, and sparkline rows', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV7Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Services').click();
    const viewTabs = page.getByRole('tablist', { name: 'Services view mode' });
    await viewTabs.getByRole('tab', { name: 'Topology' }).click();
    await expect(viewTabs.getByRole('tab', { name: 'Topology' })).toHaveAttribute('aria-selected', 'true');

    await expect(page.getByText('1 wt', { exact: true })).toBeVisible();
    await expect(page.getByText('feat-checkout.billing.test')).toBeVisible();
    await expect(page.locator('.topo-node.is-worktree')).toHaveCount(1);
    await expect(page.locator('.topo-spark-row').first()).toBeVisible();
    await assertNoHorizontalOverflow(page, 'v7 topology dark 1280x720');
  });

  test('renders Logs saved filter presets bar and supports save/delete cycle', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV7Runtime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Logs').click();
    const bar = page.getByRole('region', { name: 'Saved log filter presets' });
    await expect(bar).toBeVisible();
    await expect(bar.getByRole('button', { name: 'Errors Only', exact: true })).toBeVisible();

    await bar.getByRole('button', { name: 'Save view' }).click();
    await bar.getByLabel('Preset name').fill('Local Warn+');
    await bar.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(bar.getByRole('button', { name: 'Local Warn+', exact: true })).toBeVisible();

    await bar.getByRole('button', { name: 'Delete preset Local Warn+' }).click();
    await expect(bar.getByRole('button', { name: 'Local Warn+', exact: true })).toHaveCount(0);
  });

  test('shows StatusBar Mailpit quick-jump and stays overflow-free in dark/light + compact', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installV7Runtime(page);
    await waitForAppBoot(page);

    const mailpitBtn = page.locator('footer.statusbar').getByRole('button', { name: 'Mailpit: 3 unread', exact: true });
    await expect(mailpitBtn).toBeVisible();

    const root = page.locator('html');
    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'v7 light 1280x720');

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'Appearance' }).click();
    await page.locator('#settings-density').click();
    await page.getByRole('option', { name: /Compact/i }).first().click();
    await expect(root).toHaveAttribute('data-density', 'compact');
    await assertNoHorizontalOverflow(page, 'v7 light compact 1280x720');

    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'v7 dark compact 1280x720');
  });
});
