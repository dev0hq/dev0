import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const screenshotDir = process.env.E2E_SCREENSHOT_DIR || path.join(__dirname, 'screenshots');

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

function ensureScreenshotDir() {
  fs.mkdirSync(screenshotDir, { recursive: true });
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
  await expect(railButtonLocator(page, 'Services')).toBeVisible();
}

async function runPaletteCommand(page, label) {
  await page.getByRole('button', { name: 'Open command palette' }).click();
  const dialog = page.getByRole('dialog', { name: 'Command palette' });
  await expect(dialog).toBeVisible();
  const input = dialog.getByLabel('Filter commands');
  await input.fill(label);
  const option = dialog.getByRole('option', { name: label, exact: true });
  await expect(option).toBeVisible();
  await option.click();
  await expect(dialog).toBeHidden();
}

async function installSyntheticRuntime(page, { customHandler } = {}) {
  const svcIds = readBindingCallIds('servicesapi.ts');
  const shellIds = readBindingCallIds('shellapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const redisIds = readBindingCallIds('redisapi.ts');
  const httpIds = readBindingCallIds('httpapi.ts');
  const wsIds = readBindingCallIds('workspacesapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const sampleTopology = {
    generatedAt: '2026-12-23T09:00:00Z',
    nodes: [
      { id: 'site:billing.test', kind: 'site', label: 'billing.test', status: 'running', port: 443, detail: 'PHP 8.3 · TLS', meta: { tls: 'true', runtime: 'php 8.3' } },
      { id: 'site:api.test', kind: 'site', label: 'api.test', status: 'running', port: 443, detail: 'Node 22 · TLS', meta: { tls: 'true', runtime: 'node 22' } },
      { id: 'proxy:native', kind: 'proxy', label: 'dev0 proxy', status: 'running', port: 443, latencyMs: 1, detail: 'native · HTTP :80', meta: { engine: 'native', httpPort: '80' } },
      { id: 'pool:php-8.3', kind: 'php_pool', label: 'PHP 8.3 Pool', status: 'running', port: 9083, latencyMs: 4, detail: '4 workers', meta: { workers: '4' } },
      { id: 'svc:mysql', kind: 'service', label: 'MySQL 8.4', status: 'running', port: 3306, latencyMs: 2, detail: 'database' },
      { id: 'svc:redis', kind: 'service', label: 'Redis 7.4', status: 'running', port: 6379, latencyMs: 1, detail: 'cache' },
      { id: 'db:billing', kind: 'db', label: 'billing_dev', status: 'running', port: 3306, detail: 'mysql', meta: { engine: 'mysql' } },
      { id: 'redis:cache', kind: 'redis', label: 'cache-local', status: 'running', port: 6379, detail: 'standalone', meta: { mode: 'standalone' } },
      { id: 'tunnel:staging', kind: 'tunnel', label: 'staging-db', status: 'stopped', port: 13306, detail: 'via bastion', meta: { host: 'bastion' } },
    ],
    edges: [
      { id: 'e1', from: 'site:billing.test', to: 'proxy:native', label: 'HTTPS', kind: 'routes', active: true },
      { id: 'e2', from: 'site:api.test', to: 'proxy:native', label: 'HTTPS', kind: 'routes', active: true },
      { id: 'e3', from: 'proxy:native', to: 'pool:php-8.3', label: 'FastCGI', kind: 'fastcgi', active: true },
      { id: 'e4', from: 'proxy:native', to: 'svc:mysql', label: 'TCP', kind: 'proxy', active: true },
      { id: 'e5', from: 'proxy:native', to: 'svc:redis', label: 'RESP3', kind: 'proxy', active: true },
      { id: 'e6', from: 'pool:php-8.3', to: 'db:billing', label: 'SQL', kind: 'depends', active: true },
      { id: 'e7', from: 'svc:mysql', to: 'db:billing', label: 'pool', kind: 'depends', active: true },
      { id: 'e8', from: 'svc:redis', to: 'redis:cache', label: 'db0', kind: 'depends', active: true },
      { id: 'e9', from: 'svc:mysql', to: 'tunnel:staging', label: 'SSH', kind: 'tunnel', active: false },
    ],
    conflicts: [],
  };

  const sampleSearchHits = [
    { kind: 'site', id: 'billing.test', title: 'billing.test', subtitle: 'PHP 8.3 · TLS · D:\\www\\billing', moduleId: 'sites', targetId: 'billing.test', score: 100 },
    { kind: 'service', id: 'mysql', title: 'MySQL 8.4', subtitle: 'running · :3306', moduleId: 'services', targetId: 'mysql', score: 90 },
    { kind: 'db_conn', id: 'conn-billing', title: 'billing-local', subtitle: 'mysql · 127.0.0.1:3306', moduleId: 'database', targetId: 'conn-billing', score: 88 },
    { kind: 'db_query', id: 'q-invoices', title: 'Open billing invoices', subtitle: 'SELECT * FROM invoices WHERE status = ...', moduleId: 'database', targetId: 'q-invoices', score: 80 },
    { kind: 'http_request', id: 'req-charge', title: 'POST /v1/billing/charges', subtitle: 'Payments collection', moduleId: 'http', targetId: 'req-charge', score: 75 },
    { kind: 'ssh_host', id: 'ssh-billing', title: 'billing-staging', subtitle: 'deploy@staging.internal:22', moduleId: 'ssh', targetId: 'ssh-billing', score: 70 },
  ];

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  const dbConn = {
    id: 'conn-billing',
    label: 'billing-local',
    engine: 'mysql',
    host: '127.0.0.1',
    port: 3306,
    username: 'root',
    databaseName: 'billing_dev',
    filePath: '',
    sshHostId: '',
    tlsMode: '',
    env: 'local',
    folder: '',
    readOnly: false,
    createdAt: '2026-12-23T00:00:00Z',
  };

  const redisConn = {
    id: 'redis-local',
    label: 'cache-local',
    mode: 'standalone',
    host: '127.0.0.1',
    port: 6379,
    db: 0,
    env: 'local',
    readOnly: false,
    tls: false,
    sshHostId: '',
    protocol: 2,
    createdAt: '2026-12-23T00:00:00Z',
  };

  const sitePath = 'D:\\www\\billing';
  const localSites = [
    { name: 'billing', domain: 'billing.test', path: sitePath, runtime: 'php', tls: true },
  ];

  const workspaceInspection = {
    path: sitePath,
    hasManifest: true,
    manifestPath: `${sitePath}\\.dev0.json`,
    manifestSha256: 'a'.repeat(64),
    needsMigration: false,
    manifest: {
      schemaVersion: 5,
      name: 'billing',
      domain: 'billing.test',
      runtime: 'php',
      services: ['mysql', 'redis'],
      watchers: [],
      tasks: [],
      logFiles: [],
      routes: [],
      env: {},
      hooks: {},
    },
    trust: { trusted: true, sha256: 'a'.repeat(64), approvedAt: '2026-12-23T00:00:00Z', drift: false },
    drift: [],
  };

  bind(svcIds, 'ListServices', [
    { id: 'mysql', name: 'MySQL 8.4', category: 'database', installed: true, running: true, ports: [3306], conflictPorts: [], cpuPct: 1.2, memMb: 180 },
    { id: 'redis', name: 'Redis 7.4', category: 'cache', installed: true, running: true, ports: [6379], conflictPorts: [], cpuPct: 0.3, memMb: 24 },
  ]);
  bind(svcIds, 'ListWatchers', []);
  bind(svcIds, 'MailpitUnread', 0);
  bind(svcIds, 'GetStackTopology', sampleTopology);
  bind(svcIds, 'GetStackTopologySparklines', sampleTopology);

  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GlobalSearchV2', sampleSearchHits);
  bind(shellIds, 'ListOpenWindows', [{ windowId: 'main', module: 'services' }, { windowId: 'pop-1', module: 'logs' }]);

  bind(dbIds, 'ListDBConnections', [dbConn]);
  bind(dbIds, 'RegisteredDBEngines', ['mysql', 'mariadb', 'postgres', 'mssql', 'sqlite']);
  bind(dbIds, 'ListUnifiedDBSources', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'ListDBDatabases', [{ name: 'billing_dev', charset: 'utf8mb4', collation: 'utf8mb4_unicode_ci', sizeBytes: 102400, tableCount: 2, isSystem: false, path: '' }]);
  bind(dbIds, 'ListDBSchemas', []);
  bind(dbIds, 'ListDBTables', ['users', 'invoices']);
  bind(dbIds, 'ListDBTablesInSchema', ['users', 'invoices']);
  bind(dbIds, 'ListDBObjects', [
    { name: 'users', schema: 'billing_dev', kind: 'table', rowCountEst: 120, dataBytes: 16384, indexBytes: 8192, engine: 'InnoDB', collation: 'utf8mb4_unicode_ci', autoIncrement: '121', updatedAt: '2026-12-23', comment: '' },
    { name: 'invoices', schema: 'billing_dev', kind: 'table', rowCountEst: 48, dataBytes: 16384, indexBytes: 8192, engine: 'InnoDB', collation: 'utf8mb4_unicode_ci', autoIncrement: '49', updatedAt: '2026-12-23', comment: '' },
  ]);
  bind(dbIds, 'SearchDBCatalog', [
    { kind: 'connection', connId: 'conn-billing', connLabel: 'billing-local', engine: 'mysql', env: 'local', folder: '' },
    { kind: 'database', connId: 'conn-billing', connLabel: 'billing-local', engine: 'mysql', database: 'billing_dev' },
    { kind: 'table', connId: 'conn-billing', connLabel: 'billing-local', engine: 'mysql', database: 'billing_dev', table: 'invoices' },
  ]);
  bind(dbIds, 'GetDBSchemaCompletion', { users: ['id', 'email'], invoices: ['id', 'amount'] });
  bind(dbIds, 'GetDBTxStatus', { active: false, connId: dbConn.id });
  bind(dbIds, 'ListQueryHistory', []);
  bind(dbIds, 'ListSavedQueries', []);

  bind(redisIds, 'ListRedisConnections', [redisConn]);
  bind(redisIds, 'ListRedisConnectionFolders', { 'redis-local': 'Local' });
  bind(redisIds, 'RedisScanKeys', { cursor: 0, keys: [] });
  bind(redisIds, 'RedisKeyspaceInfo', []);

  bind(httpIds, 'ListHTTPCollections', [{ id: 'col-payments', name: 'Payments', parentId: '' }]);
  bind(httpIds, 'ListHTTPSavedRequests', []);
  bind(httpIds, 'ListHTTPHistory', []);
  bind(httpIds, 'ListHTTPEnvironments', []);
  bind(httpIds, 'ListWebhookEvents', []);
  bind(httpIds, 'ListTrafficCaptures', []);
  bind(httpIds, 'SendHTTPRequest', {
    status: 200,
    statusText: '200 OK',
    headers: { 'content-type': 'application/json' },
    body: '{"id":"inv_123","amount":4200,"currency":"USD"}',
    durationMs: 18,
    sizeBytes: 47,
  });

  bind(sitesIds, 'ListSites', localSites);
  bind(wsIds, 'ActiveWorkspace', sitePath);
  bind(wsIds, 'InspectWorkspace', workspaceInspection);
  bind(wsIds, 'GetWorkspaceVaultStatus', { path: sitePath, vaultExists: false, unsealedKeys: [] });
  bind(wsIds, 'ListWorkspaceOverlays', [
    { name: 'local', env: 'local', dbConnId: 'conn-billing', httpEnv: 'local', sshTunnels: [], safeMode: true, isProd: false, active: true },
    { name: 'prod', env: 'production', dbConnId: 'conn-prod', httpEnv: 'production', sshTunnels: ['prod-bastion'], safeMode: true, isProd: true, active: false },
  ]);

  bind(sshIds, 'ListSSHHosts', []);
  bind(pluginIds, 'ListPlugins', []);

  const saveConfigId = shellIds.get('SaveConfig');

  await page.route('**/wails/runtime', async (route) => {
    const req = route.request();
    let payload = {};
    try {
      payload = JSON.parse(req.postData() || '{}');
    } catch {
      payload = {};
    }
    const methodId = Number(payload.args?.methodID);
    const args = Array.isArray(payload.args?.args) ? payload.args.args : [];
    let data = [];
    if (customHandler) {
      const custom = customHandler(methodId, args, payload);
      if (custom !== undefined) {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(custom) });
        return;
      }
    }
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
}

test.describe('dev0 v6.0.0 feature matrix & screenshots', () => {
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
    ensureScreenshotDir();
  });

  test.afterEach(async () => {
    expect(pageErrors, `Unexpected page errors:\n${pageErrors.join('\n')}`).toEqual([]);
    expect(consoleErrors, `Unexpected console errors:\n${consoleErrors.join('\n')}`).toEqual([]);
  });

  test('renders Services Stack Topology in dark/light and Global Search v2 palette', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installSyntheticRuntime(page);

    await railButtonLocator(page, 'Services').click();
    const viewModeTabs = page.getByRole('tablist', { name: 'Services view mode' });
    await expect(viewModeTabs).toBeVisible();
    await viewModeTabs.getByRole('tab', { name: 'Topology' }).click();
    await expect(viewModeTabs.getByRole('tab', { name: 'Topology' })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('billing.test')).toBeVisible();
    await expect(page.getByText('dev0 proxy')).toBeVisible();
    await expect(page.getByText('PHP 8.3 Pool')).toBeVisible();

    const root = page.locator('html');
    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'Stack Topology dark 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'v6-topology-dark.png') });

    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'Stack Topology light 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'v6-topology-light.png') });

    // Switch back to Dark and capture Global Search v2 palette
    await runPaletteCommand(page, 'Theme: Dark');
    await page.getByRole('button', { name: 'Open command palette' }).click();
    const dialog = page.getByRole('dialog', { name: 'Command palette' });
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Filter commands').fill('billing');
    await expect(dialog.getByText('POST /v1/billing/charges')).toBeVisible();
    await expect(dialog.getByText('Open billing invoices')).toBeVisible();
    await page.screenshot({ path: path.join(screenshotDir, 'v6-search-dark.png') });
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
  });

  test('verifies Redis v2 tabs, HTTP v2 spec dialog & response sub-tabs, DB Data Diff & Ctrl+P, and Workspaces overlays/bundle', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installSyntheticRuntime(page);

    // 1. Redis v2: Lua & Pipeline + Memory & Monitor
    await railButtonLocator(page, 'Redis').click();
    const redisTabs = page.getByRole('tablist', { name: 'Redis pane mode' });
    await expect(redisTabs).toBeVisible();
    await redisTabs.getByRole('tab', { name: 'Lua & Pipeline' }).click();
    await expect(redisTabs.getByRole('tab', { name: 'Lua & Pipeline' })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tab', { name: 'Lua Script' })).toBeVisible();
    await expect(page.getByRole('tab', { name: 'Pipeline Batch' })).toBeVisible();
    await redisTabs.getByRole('tab', { name: 'Memory & Monitor' }).click();
    await expect(redisTabs.getByRole('tab', { name: 'Memory & Monitor' })).toHaveAttribute('aria-selected', 'true');

    // 2. HTTP v2: Import/Export Spec dialog + Extractors / Diff sub-tabs
    await railButtonLocator(page, 'HTTP').click();
    await page.getByRole('button', { name: 'Import or export API spec' }).click();
    const specDialog = page.getByRole('dialog', { name: 'Import / Export API Spec' });
    await expect(specDialog).toBeVisible();
    await expect(specDialog.getByRole('tablist', { name: 'Spec dialog mode' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(specDialog).toBeHidden();

    // Send synthetic request so Response pane shows Extractors & Diff sub-tabs
    await page.getByLabel('Request URL').fill('http://127.0.0.1:8080/v1/invoices');
    await page.getByRole('button', { name: 'Send', exact: true }).click();
    const respTabs = page.getByRole('tablist', { name: 'Response view' });
    await expect(respTabs.getByRole('tab', { name: /Extractors/ })).toBeVisible();
    await expect(respTabs.getByRole('tab', { name: /Diff/ })).toBeVisible();
    await respTabs.getByRole('tab', { name: /Extractors/ }).click();
    await expect(respTabs.getByRole('tab', { name: /Extractors/ })).toHaveAttribute('aria-selected', 'true');
    await respTabs.getByRole('tab', { name: /Diff/ }).click();
    await expect(respTabs.getByRole('tab', { name: /Diff/ })).toHaveAttribute('aria-selected', 'true');

    // 3. Database: Schema Diff | Data Diff + Ctrl+P Quick Jump
    await railButtonLocator(page, 'Databases').click();
    const dbTabs = page.getByRole('tablist', { name: 'Database workspace tabs' });
    await dbTabs.getByRole('tab', { name: /^Diff/ }).click();
    const diffMode = page.getByRole('tablist', { name: 'Diff mode' });
    await expect(diffMode.getByRole('tab', { name: 'Schema Diff' })).toBeVisible();
    await expect(diffMode.getByRole('tab', { name: 'Data Diff' })).toBeVisible();
    await diffMode.getByRole('tab', { name: 'Data Diff' }).click();
    await expect(diffMode.getByRole('tab', { name: 'Data Diff' })).toHaveAttribute('aria-selected', 'true');

    await page.keyboard.press('Control+p');
    const qjDialog = page.getByRole('dialog', { name: 'Quick jump' });
    await expect(qjDialog).toBeVisible();
    await expect(qjDialog.getByText('Connections', { exact: true })).toBeVisible();
    await expect(qjDialog.getByText('Databases', { exact: true })).toBeVisible();
    await expect(qjDialog.getByText('Tables', { exact: true })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(qjDialog).toBeHidden();

    // 4. Workspaces: Overlays panel & Team Bundle dialog
    await railButtonLocator(page, 'Workspaces').click();
    await expect(page.getByRole('button', { name: 'Bundle' })).toBeVisible();
    await page.getByText('billing.test').first().click();
    const overlaysRegion = page.getByRole('region', { name: 'Workspace overlays' });
    await expect(overlaysRegion).toBeVisible();
    await expect(overlaysRegion.getByText('Overlays (.dev0.json v10)')).toBeVisible();
    await expect(overlaysRegion.getByText('prod', { exact: true })).toBeVisible();

    await page.getByRole('button', { name: 'Bundle' }).click();
    const bundleDialog = page.getByRole('dialog', { name: /Team Bundle/ });
    await expect(bundleDialog).toBeVisible();
    await expect(bundleDialog.getByRole('tab', { name: 'Export' })).toBeVisible();
    await expect(bundleDialog.getByRole('tab', { name: 'Import' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(bundleDialog).toBeHidden();
  });
});
