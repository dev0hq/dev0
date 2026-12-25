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

function workspaceTabLocator(page, label) {
  const tabs = page.getByRole('tablist', { name: 'Database workspace tabs' });
  return tabs.getByRole('tab', { name: new RegExp(`^${escapeRegExp(label)}(?:\\s+\\d+)?$`) });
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

async function typeIntoSqlEditor(page, sqlText) {
  const cm = page.locator('.cm-content').first();
  const ta = page.locator('textarea.sql-editor, textarea[aria-label*="SQL"]').first();
  await expect(cm.or(ta).first()).toBeVisible();
  if ((await cm.count()) > 0 && (await cm.isVisible())) {
    await cm.click();
    await page.keyboard.press('Control+a');
    await page.keyboard.insertText(sqlText);
  } else {
    await ta.fill(sqlText);
  }
}

async function installDbV7Runtime(page) {
  const dbIds = readBindingCallIds('dbapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');
  const shellIds = readBindingCallIds('shellapi.ts');

  const conn = {
    id: 'conn-local-pg',
    label: 'local-pg',
    engine: 'postgres',
    host: '127.0.0.1',
    port: 5432,
    username: 'postgres',
    databaseName: 'app_dev',
    filePath: '',
    sshHostId: '',
    tlsMode: '',
    env: 'local',
    folder: '',
    readOnly: false,
    createdAt: '2026-12-25T09:00:00Z',
  };

  const explainResult = {
    engine: 'postgres',
    format: 'json',
    statement: 'SELECT * FROM orders',
    rawPlan: JSON.stringify([{ Plan: { 'Node Type': 'Seq Scan', 'Relation Name': 'orders', 'Total Cost': 24.5, 'Plan Rows': 420 } }]),
    root: [
      {
        id: 'n0',
        op: 'Seq Scan',
        relation: 'orders',
        estimatedCost: 24.5,
        estimatedRows: 420,
        warning: 'Full sequential scan on orders',
      },
    ],
    flat: [
      {
        id: 'n0',
        op: 'Seq Scan',
        relation: 'orders',
        estimatedCost: 24.5,
        estimatedRows: 420,
        warning: 'Full sequential scan on orders',
      },
    ],
    totalCost: 24.5,
    durationMs: 3,
    analyzed: false,
    warnings: ['Full sequential scan on orders'],
  };

  const repoQueries = [
    {
      fileName: 'active-orders.sql',
      name: 'Active Orders',
      folder: 'billing',
      description: 'Open orders awaiting fulfillment',
      connection: 'local-pg',
      database: 'app_dev',
      sql: 'SELECT id, total FROM orders WHERE status = :status;',
    },
  ];

  const schedules = [
    {
      id: 'sched-1',
      connectionId: 'conn-local-pg',
      label: 'Nightly Encrypted PG Backup',
      cron: '0 2 * * *',
      backupDir: 'D:\\backups\\pg',
      retention: 7,
      passphraseRef: 'keyring:sched-1',
      enabled: true,
      createdAt: '2026-12-25T08:00:00Z',
      updatedAt: '2026-12-25T08:00:00Z',
    },
  ];

  const queryResult = {
    columns: ['id', 'status'],
    rows: [[101, 'paid']],
    rowCount: 1,
    totalCount: 1,
    durationMs: 2,
    truncated: false,
    message: '',
    resultSets: [],
  };

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(dbIds, 'ListDBConnections', [conn]);
  bind(dbIds, 'RegisteredDBEngines', ['postgres', 'mysql', 'sqlite']);
  bind(dbIds, 'ListUnifiedDBSources', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'ListDBDatabases', [{ name: 'app_dev', charset: 'UTF8', collation: '', sizeBytes: 102400, tableCount: 2, isSystem: false, path: '' }]);
  bind(dbIds, 'ListDBSchemas', ['public']);
  bind(dbIds, 'ListDBTables', ['orders', 'users']);
  bind(dbIds, 'ListDBTablesInSchema', ['orders', 'users']);
  bind(dbIds, 'ListDBObjects', [
    { name: 'orders', schema: 'public', kind: 'table', rowCountEst: 420, dataBytes: 16384, indexBytes: 8192, engine: '', collation: '', autoIncrement: '', updatedAt: '', comment: '' },
  ]);
  bind(dbIds, 'GetDBSchemaCompletion', { orders: ['id', 'status', 'total'] });
  bind(dbIds, 'GetDBTxStatus', { active: false, connId: conn.id });
  bind(dbIds, 'ListQueryHistory', []);
  bind(dbIds, 'ListSavedQueries', []);
  bind(dbIds, 'ExplainDBQueryPlan', explainResult);
  bind(dbIds, 'RunDBQuery', queryResult);
  bind(dbIds, 'RunDBQueryInDatabase', queryResult);
  bind(dbIds, 'RunDBQueryWithTimeout', queryResult);
  bind(dbIds, 'ListWorkspaceSQLQueries', repoQueries);
  bind(dbIds, 'ListDBBackupSchedules', schedules);
  bind(sshIds, 'ListSSHHosts', []);
  bind(pluginIds, 'ListPlugins', []);
  bind(shellIds, 'GetEnv', {});

  const saveConfigId = shellIds.get('SaveConfig');
  const runQueryIds = new Set([dbIds.get('RunDBQuery'), dbIds.get('RunDBQueryInDatabase'), dbIds.get('RunDBQueryWithTimeout')]);
  let lastExecutedSql = '';

  await page.route('**/wails/runtime', async (route) => {
    let payload = {};
    try {
      payload = JSON.parse(route.request().postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const args = Array.isArray(payload.args?.args) ? payload.args.args : [];
    if (runQueryIds.has(methodId)) {
      lastExecutedSql = args.find((a) => typeof a === 'string' && a.toUpperCase().includes('SELECT')) || '';
    }
    let data = [];
    if (payload.object === 0 && methodId === saveConfigId && args.length > 0) {
      data = args[0];
    } else if (payload.object === 0 && byId.has(methodId)) {
      data = byId.get(methodId);
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.evaluate(() => {
    window.wails = { invoke: () => {} };
  });

  return { getLastSql: () => lastExecutedSql };
}

test.describe('Database Explain, Params, Repo SQL & Backup Schedules v7 E2E', () => {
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

  test('runs visual EXPLAIN plan and highlights sequential scan warning', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installDbV7Runtime(page);

    await railButtonLocator(page, 'Databases').click();
    await page.locator('aside.db-sidebar').getByText('local-pg', { exact: true }).click();
    await workspaceTabLocator(page, 'Query').click();

    await typeIntoSqlEditor(page, 'SELECT * FROM orders');
    await page.getByRole('button', { name: 'Explain', exact: true }).click();

    const outTabs = page.getByRole('tablist', { name: 'Query output tabs' });
    await expect(outTabs.getByRole('tab', { name: /Plan/ })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('1 seq scan', { exact: true })).toBeVisible();
    await expect(page.getByText('Seq Scan', { exact: true })).toBeVisible();
    await expect(page.getByRole('tablist', { name: 'Explain plan view mode' })).toBeVisible();
  });

  test('prompts for named SQL parameters and submits resolved SQL', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    const runtime = await installDbV7Runtime(page);

    await railButtonLocator(page, 'Databases').click();
    await page.locator('aside.db-sidebar').getByText('local-pg', { exact: true }).click();
    await workspaceTabLocator(page, 'Query').click();

    await typeIntoSqlEditor(page, 'SELECT id, status FROM orders WHERE status = :status');
    await page.getByRole('region', { name: /Database workbench/ }).getByRole('button', { name: 'Run', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: 'Query parameters' });
    await expect(dialog).toBeVisible();
    await dialog.locator('#sql-param-status').fill('paid');
    await expect(dialog.locator('pre.pp-preview')).toContainText("'paid'");
    await dialog.getByRole('button', { name: 'Run query' }).click();
    await expect(dialog).toBeHidden();
    await expect.poll(() => runtime.getLastSql()).toContain("'paid'");
  });

  test('opens .dev0/queries repo SQL drawer and renders Backup Schedules tab', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installDbV7Runtime(page);

    await railButtonLocator(page, 'Databases').click();
    await page.locator('aside.db-sidebar').getByText('local-pg', { exact: true }).click();
    await workspaceTabLocator(page, 'Query').click();

    await page.getByRole('button', { name: 'Repo SQL', exact: true }).click();
    const drawer = page.getByRole('complementary', { name: 'Repository SQL queries' });
    await expect(drawer).toBeVisible();
    await drawer.getByLabel('Workspace project directory').fill('D:\\www\\app');
    await drawer.getByRole('button', { name: 'Load', exact: true }).click();
    await expect(drawer.getByText('Active Orders')).toBeVisible();
    await drawer.getByRole('button', { name: 'Close repo SQL queries' }).click();
    await expect(drawer).toBeHidden();

    // Backup Schedules panel
    await workspaceTabLocator(page, 'Backups').click();
    const backupTabs = page.getByRole('tablist', { name: 'Backup views' });
    await expect(backupTabs.getByRole('tab', { name: /Schedules/ })).toBeVisible();
    await backupTabs.getByRole('tab', { name: /Schedules/ }).click();
    await expect(backupTabs.getByRole('tab', { name: /Schedules/ })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('Nightly Encrypted PG Backup')).toBeVisible();
    await expect(page.getByText('0 2 * * *')).toBeVisible();
  });
});
