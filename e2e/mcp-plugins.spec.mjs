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

async function installMcpPluginsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const httpIds = readBindingCallIds('httpapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');

  const rules = [];
  const auditEntries = [
    {
      id: 'aud-1',
      time: '2026-12-25T10:00:00Z',
      tool: 'db_write_query',
      mode: 'interactive-write',
      status: 'approved',
      summary: 'allowed by non-prod once session rule',
    },
    {
      id: 'aud-2',
      time: '2026-12-25T10:01:00Z',
      tool: 'service_restart',
      mode: 'interactive-write',
      status: 'denied',
      summary: 'rejected by operator',
    },
  ];

  const capturedTraffic = [
    {
      id: 'tx-100',
      method: 'GET',
      url: 'http://billing.test/api/invoices',
      host: 'billing.test',
      statusCode: 200,
      durationMs: 14,
      reqHeaders: { accept: 'application/json', authorization: '[REDACTED]' },
      reqBody: '',
      respHeaders: { 'content-type': 'application/json' },
      respBody: '{"items":[]}',
      capturedAt: '2026-12-25T10:02:00Z',
      truncated: false,
    },
  ];

  const traceSummaries = [
    {
      id: 'tx-100',
      method: 'GET',
      url: 'http://billing.test/api/invoices',
      host: 'billing.test',
      statusCode: 200,
      durationMs: 14,
      capturedAt: '2026-12-25T10:02:00Z',
      queryCount: 1,
      logCount: 1,
      mailCount: 0,
    },
  ];

  const traceDetail = {
    summary: traceSummaries[0],
    queries: [{ sql: 'SELECT * FROM invoices LIMIT 20', durationMs: 2, engine: 'mysql' }],
    logs: [{ source: 'nginx', level: 'info', line: 'GET /api/invoices 200 14ms' }],
    mail: [],
  };

  let exportedFormat = '';

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(shellIds, 'GetUpdateStatus', { current: '7.0.0', latest: '7.0.0', available: false, status: 'idle', state: 'idle' });
  bind(shellIds, 'GetMCPHubStatus', { running: true, url: 'http://127.0.0.1:4777/mcp', port: 4777, mode: 'interactive-write', tokenPreview: 'dev0_***', auditCount: 2, pendingCount: 0 });
  bind(shellIds, 'ListPendingMCPWrites', []);
  bind(shellIds, 'ListMCPAuditLog', auditEntries);
  bind(httpIds, 'TrafficProxyStatus', { running: true, listenAddr: '127.0.0.1:4800', targetURL: 'http://billing.test', count: 1 });
  bind(httpIds, 'ListCapturedTraffic', capturedTraffic);
  bind(httpIds, 'ListRequestTraces', traceSummaries);
  bind(httpIds, 'GetRequestTraceDetail', traceDetail);
  bind(httpIds, 'SetRequestTraceEnabled', true);
  bind(httpIds, 'ListHTTPCollections', []);
  bind(httpIds, 'ListHTTPSavedRequests', []);
  bind(httpIds, 'ListHTTPHistory', []);
  bind(httpIds, 'ListHTTPEnvironments', []);
  bind(httpIds, 'ListWebhookEvents', []);
  bind(sitesIds, 'ListSites', []);

  const listRulesId = shellIds.get('ListMCPToolSessionRules');
  const setRuleId = shellIds.get('SetMCPToolSessionRule');
  const clearRulesId = shellIds.get('ClearMCPToolSessionRules');
  const exportAuditId = shellIds.get('ExportMCPAuditLog');
  const saveFileId = shellIds.get('SaveFileWithDialog');
  const saveConfigId = shellIds.get('SaveConfig');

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
    if (payload.object === 0 && methodId === saveConfigId && args.length > 0) {
      data = args[0];
    } else if (payload.object === 0 && methodId === listRulesId) {
      data = [...rules];
    } else if (payload.object === 0 && methodId === setRuleId) {
      const rule = {
        tool: String(args[0] || ''),
        scope: String(args[1] || 'once'),
        nonProdOnly: true,
        createdAt: '2026-12-25T10:03:00Z',
        usesRemaining: args[1] === 'session' ? -1 : 1,
      };
      rules.push(rule);
      data = rule;
    } else if (payload.object === 0 && methodId === clearRulesId) {
      const target = String(args[0] || '');
      if (!target) {
        rules.length = 0;
      } else {
        const idx = rules.findIndex((r) => r.tool === target);
        if (idx >= 0) rules.splice(idx, 1);
      }
      data = null;
    } else if (payload.object === 0 && methodId === exportAuditId) {
      exportedFormat = String(args[0] || 'json');
      data = exportedFormat === 'csv' ? 'id,tool,status\naud-1,db_write_query,approved\n' : JSON.stringify(auditEntries);
    } else if (payload.object === 0 && methodId === saveFileId) {
      data = 'D:\\exports\\dev0-mcp-audit.' + (exportedFormat || 'json');
    } else if (payload.object === 0 && byId.has(methodId)) {
      data = byId.get(methodId);
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.evaluate(() => {
    window.wails = { invoke: () => {} };
  });

  return { getExportedFormat: () => exportedFormat };
}

test.describe('MCP Policy Rules, Daemon Ownership & Request Trace Drawer v7 E2E', () => {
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

  test('blocks wildcard MCP rules and manages non-prod session rules', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installMcpPluginsRuntime(page);

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'AI & MCP Hub' }).click();
    await expect(page.getByText('Session Approval Rules (Non-Prod Only)')).toBeVisible();

    const toolInput = page.getByLabel('Exact MCP tool name');
    await toolInput.fill('db_*');
    await page.getByRole('button', { name: 'Add rule' }).click();
    await expect(page.getByRole('alert')).toContainText('Wildcard rules are blocked');

    await toolInput.fill('db_write_query');
    await page.getByRole('button', { name: 'Add rule' }).click();
    await expect(page.getByText('1 active')).toBeVisible();
    await expect(page.getByRole('cell', { name: 'db_write_query' }).first()).toBeVisible();

    await page.getByRole('button', { name: 'Remove rule for db_write_query' }).click();
    await expect(page.getByText('0 active')).toBeVisible();
  });

  test('filters redacted MCP audit log and exports JSON & CSV', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    const runtime = await installMcpPluginsRuntime(page);

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'AI & MCP Hub' }).click();
    await expect(page.getByText('Redacted Audit Log (SQLite)')).toBeVisible();
    await expect(page.getByText('2 / 2 (max 1000)')).toBeVisible();

    await page.getByLabel('Filter MCP audit log').fill('service_restart');
    await expect(page.getByText('1 / 2 (max 1000)')).toBeVisible();
    await page.getByLabel('Filter MCP audit log').fill('');

    await page.getByRole('button', { name: 'JSON', exact: true }).click();
    await expect.poll(() => runtime.getExportedFormat()).toBe('json');
    await expect(page.getByText('Exported JSON', { exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'CSV', exact: true }).click();
    await expect.poll(() => runtime.getExportedFormat()).toBe('csv');
    await expect(page.getByText('Exported CSV', { exact: true })).toBeVisible();
  });

  test('renders IPC v6 daemon ownership toggles and opens Request Trace drawer from HTTP Traffic', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installMcpPluginsRuntime(page);

    await railButtonLocator(page, 'Settings').click();
    await page.getByRole('tab', { name: 'General & Daemon' }).click();
    await expect(page.getByText('Own local reverse proxy in dev0d')).toBeVisible();
    await expect(page.getByText('Own SSH & devbox tunnels in dev0d')).toBeVisible();
    await expect(page.getByText('Own scheduled jobs in dev0d')).toBeVisible();

    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('tab', { name: 'Traffic' }).click();
    await expect(page.getByText('/api/invoices').first()).toBeVisible();
    await page.getByText('/api/invoices').first().click();
    await page.getByRole('button', { name: 'Open trace' }).click();
    await expect(page.getByText('Request Traces')).toBeVisible();
    await expect(page.getByRole('tablist', { name: 'Trace correlation sections' })).toBeVisible();
  });
});
