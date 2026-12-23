import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { expect, test } from '@playwright/test';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const screenshotDir = process.env.E2E_SCREENSHOT_DIR || path.join(__dirname, 'screenshots');

const WORKSPACE_TABS = ['Database', 'Table', 'Data', 'Query', 'ER', 'Diff', 'Backups', 'Server'];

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
  await expect(railButtonLocator(page, 'Databases')).toBeVisible();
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

function buildSyntheticHandlers() {
  const dbIds = readBindingCallIds('dbapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');
  const shellIds = readBindingCallIds('shellapi.ts');

  const conn = {
    id: 'conn-local-mysql',
    label: 'local-mysql',
    engine: 'mysql',
    host: '127.0.0.1',
    port: 3306,
    username: 'root',
    databaseName: '',
    filePath: '',
    sshHostId: '',
    tlsMode: '',
    env: 'local',
    readOnly: false,
    createdAt: '2026-12-23T00:00:00Z',
  };

  const databases = [
    { name: 'app_dev', charset: 'utf8mb4', collation: 'utf8mb4_unicode_ci', sizeBytes: 42991616, tableCount: 4, isSystem: false, path: '' },
    { name: 'analytics', charset: 'utf8mb4', collation: 'utf8mb4_unicode_ci', sizeBytes: 12582912, tableCount: 2, isSystem: false, path: '' },
    { name: 'information_schema', charset: 'utf8mb3', collation: 'utf8mb3_general_ci', sizeBytes: 0, tableCount: 0, isSystem: true, path: '' },
  ];

  const objects = [
    { name: 'users', schema: 'app_dev', kind: 'table', rowCountEst: 1280, dataBytes: 163840, indexBytes: 65536, engine: 'InnoDB', collation: 'utf8mb4_unicode_ci', autoIncrement: '1281', updatedAt: '2026-12-23', comment: 'Registered accounts' },
    { name: 'orders', schema: 'app_dev', kind: 'table', rowCountEst: 4820, dataBytes: 524288, indexBytes: 131072, engine: 'InnoDB', collation: 'utf8mb4_unicode_ci', autoIncrement: '4821', updatedAt: '2026-12-23', comment: 'Customer orders' },
    { name: 'active_orders', schema: 'app_dev', kind: 'view', rowCountEst: 0, dataBytes: 0, indexBytes: 0, engine: '', collation: '', autoIncrement: '', updatedAt: '', comment: 'Open orders view' },
    { name: 'orders_audit_ai', schema: 'app_dev', kind: 'trigger', rowCountEst: 0, dataBytes: 0, indexBytes: 0, engine: '', collation: '', autoIncrement: '', updatedAt: '', comment: 'Audit insert trigger', subType: 'AFTER INSERT' },
  ];

  const usersSchema = {
    engine: 'mysql',
    database: 'app_dev',
    table: 'users',
    createSQL: 'CREATE TABLE `users` (\n  `id` bigint unsigned NOT NULL AUTO_INCREMENT,\n  `email` varchar(191) NOT NULL,\n  `name` varchar(120) NOT NULL,\n  `status` varchar(32) NOT NULL DEFAULT \'active\',\n  PRIMARY KEY (`id`),\n  UNIQUE KEY `idx_users_email` (`email`)\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;',
    tableEngine: 'InnoDB',
    collation: 'utf8mb4_unicode_ci',
    comment: 'Registered accounts',
    autoIncrement: '1281',
    columns: [
      { name: 'id', type: 'bigint unsigned', nullable: false, primaryKey: true, autoIncrement: true, unique: true, default: '', extra: 'auto_increment', collation: '', comment: '' },
      { name: 'email', type: 'varchar(191)', nullable: false, primaryKey: false, autoIncrement: false, unique: true, default: '', extra: '', collation: 'utf8mb4_unicode_ci', comment: '' },
      { name: 'name', type: 'varchar(120)', nullable: false, primaryKey: false, autoIncrement: false, unique: false, default: '', extra: '', collation: 'utf8mb4_unicode_ci', comment: '' },
      { name: 'status', type: 'varchar(32)', nullable: false, primaryKey: false, autoIncrement: false, unique: false, default: 'active', extra: '', collation: 'utf8mb4_unicode_ci', comment: '' },
    ],
    indexes: [
      { name: 'PRIMARY', unique: true, primary: true, columns: ['id'] },
      { name: 'idx_users_email', unique: true, primary: false, columns: ['email'] },
    ],
    foreignKeys: [],
    triggers: [],
  };

  const previewResult = {
    columns: ['id', 'email', 'name', 'status'],
    rows: [
      [1, 'maya@example.test', 'Maya Rai', 'active'],
      [2, 'arjun@example.test', 'Arjun KC', 'active'],
      [3, 'tara@example.test', 'Tara Gurung', 'pending'],
    ],
    rowCount: 3,
    totalCount: 1280,
    durationMs: 4,
    truncated: false,
    message: '',
    resultSets: [],
  };

  const erDiagram = {
    tables: [
      { name: 'users', columns: usersSchema.columns.map((c) => ({ name: c.name, type: c.type, nullable: c.nullable, primaryKey: c.primaryKey, default: c.default })) },
      { name: 'orders', columns: [{ name: 'id', type: 'bigint', nullable: false, primaryKey: true, default: '' }, { name: 'user_id', type: 'bigint', nullable: false, primaryKey: false, default: '' }] },
    ],
    edges: [{ name: 'fk_orders_user', fromTable: 'orders', fromCol: 'user_id', toTable: 'users', toCol: 'id', onDelete: 'CASCADE', onUpdate: 'RESTRICT' }],
    mermaid: 'erDiagram\n  users ||--o{ orders : fk_orders_user',
  };

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(dbIds, 'ListDBConnections', [conn]);
  bind(dbIds, 'RegisteredDBEngines', ['mysql', 'postgres', 'sqlite']);
  bind(dbIds, 'ListUnifiedDBSources', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'ListDBDatabases', databases);
  bind(dbIds, 'ListDBSchemas', []);
  bind(dbIds, 'ListDBTables', ['users', 'orders']);
  bind(dbIds, 'ListDBTablesInSchema', ['users', 'orders']);
  bind(dbIds, 'ListDBObjects', objects);
  bind(dbIds, 'GetDBSchemaCompletion', { users: ['id', 'email', 'name', 'status'], orders: ['id', 'user_id', 'total'] });
  bind(dbIds, 'DescribeDBTable', usersSchema.columns);
  bind(dbIds, 'DescribeDBTableInDatabase', usersSchema.columns);
  bind(dbIds, 'GetDBTableFullSchema', usersSchema);
  bind(dbIds, 'PreviewTableAlterBatchSQL', []);
  bind(dbIds, 'GetDBForeignKeys', []);
  bind(dbIds, 'PreviewDBTableWithOptions', previewResult);
  bind(dbIds, 'ListQueryHistory', []);
  bind(dbIds, 'ListSavedQueries', []);
  bind(dbIds, 'GetDBTxStatus', { active: false, connId: conn.id });
  bind(dbIds, 'GetDBERDiagram', erDiagram);
  bind(dbIds, 'GetDBERDiagramInDatabase', erDiagram);
  bind(dbIds, 'GetDBServerSummary', {
    engine: 'mysql',
    version: '8.4.3',
    uptimeSec: 172845,
    activeConns: 6,
    currentUser: 'root@127.0.0.1',
    hostname: 'dev-local',
    readOnly: false,
  });
  bind(dbIds, 'ListDBServerProcesses', [
    { id: '14', user: 'root', host: '127.0.0.1:51234', database: 'app_dev', command: 'Query', timeSec: 1, state: 'executing', query: 'SELECT * FROM orders LIMIT 50' },
  ]);
  bind(dbIds, 'ListDBServerVariables', [
    { name: 'max_connections', value: '151', category: 'connections' },
    { name: 'innodb_buffer_pool_size', value: '134217728', category: 'innodb' },
  ]);
  bind(dbIds, 'ListDBServerStatus', [
    { name: 'Threads_connected', value: '6', category: 'threads' },
  ]);
  bind(dbIds, 'ListDBServerUsers', [
    { name: 'root', host: '127.0.0.1', isSuper: true, plugin: 'caching_sha2_password' },
  ]);
  bind(sshIds, 'ListSSHHosts', []);
  bind(pluginIds, 'ListPlugins', []);
  bind(shellIds, 'GetEnv', {});

  return { byId, dbIds, shellIds };
}

test.describe('Database Workbench v5.0 (HeidiSQL split)', () => {
  /** @type {string[]} */
  let consoleErrors = [];
  /** @type {string[]} */
  let pageErrors = [];

  test.beforeEach(async ({ page }) => {
    consoleErrors = [];
    pageErrors = [];
    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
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

  test('renders Connections-only sidebar, 8 workspace tabs, SQL Log toggle, keyboard focus, and themes (stock dev0-server)', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await railButtonLocator(page, 'Databases').click();
    await expect(railButtonLocator(page, 'Databases')).toHaveAttribute('aria-current', 'page');

    const sidebar = page.locator('aside.db-sidebar');
    await expect(sidebar).toBeVisible();
    await expect(sidebar.getByText('Connections', { exact: true })).toBeVisible();
    await expect(sidebar.getByLabel('Filter connections')).toBeVisible();
    await expect(sidebar.getByPlaceholder(/Filter tables/i)).toHaveCount(0);
    await expect(sidebar.getByLabel(/Filter tables/i)).toHaveCount(0);

    const tablist = page.getByRole('tablist', { name: 'Database workspace tabs' });
    await expect(tablist).toBeVisible();
    for (const label of WORKSPACE_TABS) {
      await expect(workspaceTabLocator(page, label), `Missing workspace tab ${label}`).toBeVisible();
    }

    await expect(page.getByText('No connection selected')).toBeVisible();

    // Enabled empty-state tabs switch cleanly without errors.
    await workspaceTabLocator(page, 'Backups').click();
    await expect(workspaceTabLocator(page, 'Backups')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('No backups yet')).toBeVisible();

    await workspaceTabLocator(page, 'Database').click();
    await expect(workspaceTabLocator(page, 'Database')).toHaveAttribute('aria-selected', 'true');

    // Toggle SQL Activity Log strip open and closed.
    const sqlLogStrip = page.getByRole('region', { name: 'SQL activity log' });
    const stripToggle = sqlLogStrip.locator('button.act-toggle');
    await expect(stripToggle).toHaveAttribute('aria-expanded', 'false');

    const topSqlLogBtn = page.locator('nav[aria-label="Database workspace views"]').getByRole('button', { name: /SQL Log \(\d+\)/ });
    await topSqlLogBtn.focus();
    await expect(topSqlLogBtn).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(stripToggle).toHaveAttribute('aria-expanded', 'true');
    await expect(sqlLogStrip.getByText('No SQL statements recorded yet.')).toBeVisible();

    await topSqlLogBtn.click();
    await expect(stripToggle).toHaveAttribute('aria-expanded', 'false');

    // Keyboard focus sanity on filter input and active tab.
    const filterInput = sidebar.getByLabel('Filter connections');
    await filterInput.focus();
    await expect(filterInput).toBeFocused();

    // Dark & Light theme overflow checks.
    const root = page.locator('html');
    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'Database dark 1280x720');

    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'Database light 1280x720');
  });

  test('switches through all 8 tabs with active server connection and captures dark/light screenshots', async ({ page }) => {
    const { byId, shellIds } = buildSyntheticHandlers();
    const saveConfigId = shellIds.get('SaveConfig');

    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);

    await page.route('**/wails/runtime', async (route) => {
      const req = route.request();
      let payload = {};
      try {
        payload = JSON.parse(req.postData() || '{}');
      } catch {
        payload = {};
      }
      const methodId = Number(payload.args?.methodID);
      let data = [];
      if (payload.object === 0 && methodId === saveConfigId && Array.isArray(payload.args?.args)) {
        data = payload.args.args[0];
      } else if (payload.object === 0 && byId.has(methodId)) {
        data = byId.get(methodId);
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(data),
      });
    });

    await page.evaluate(() => {
      window.wails = { invoke: () => {} };
    });

    await railButtonLocator(page, 'Databases').click();

    const sidebar = page.locator('aside.db-sidebar');
    await expect(sidebar.getByText('local-mysql').first()).toBeVisible();
    await expect(sidebar.getByPlaceholder(/Filter tables/i)).toHaveCount(0);

    // Expand server connection to show databases tree only (no tables list).
    const expandBtn = sidebar.getByRole('button', { name: 'Expand local-mysql' });
    await expandBtn.click();
    const appDevBtn = sidebar.locator('button.db-btn', { hasText: 'app_dev' });
    const analyticsBtn = sidebar.locator('button.db-btn', { hasText: 'analytics' });
    await expect(appDevBtn).toBeVisible();
    await expect(analyticsBtn).toBeVisible();
    await expect(sidebar.locator('button.db-btn', { hasText: 'information_schema' })).toHaveCount(0);

    // Pick app_dev database and verify objects in right Database tab.
    await appDevBtn.click();
    await expect(page.locator('table.obj-table')).toBeVisible();
    await expect(page.locator('table.obj-table').getByText('users', { exact: true })).toBeVisible();
    await expect(page.locator('table.obj-table').getByText('orders', { exact: true })).toBeVisible();

    // Ensure dark theme and capture dark Database Workbench screenshot.
    const root = page.locator('html');
    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'Database populated dark 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'database-dark.png') });

    // Light theme screenshot.
    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'Database populated light 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'database-light.png') });

    // Switch back to Dark and walk all 8 workspace tabs.
    await runPaletteCommand(page, 'Theme: Dark');

    // Open users table data from Objects pane so Data & Table tabs have a selected table.
    await page.locator('table.obj-table').getByText('users', { exact: true }).dblclick();
    await expect(workspaceTabLocator(page, 'Data')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('maya@example.test')).toBeVisible();

    // Table Designer
    await workspaceTabLocator(page, 'Table').click();
    await expect(workspaceTabLocator(page, 'Table')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tab', { name: /Columns/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /Indexes/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /Foreign Keys/ })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'Tab Table');

    // Query
    await workspaceTabLocator(page, 'Query').click();
    await expect(workspaceTabLocator(page, 'Query')).toHaveAttribute('aria-selected', 'true');
    await assertNoHorizontalOverflow(page, 'Tab Query');

    // ER
    await workspaceTabLocator(page, 'ER').click();
    await expect(workspaceTabLocator(page, 'ER')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('button', { name: 'Mermaid', exact: true })).toBeVisible();
    await assertNoHorizontalOverflow(page, 'Tab ER');

    // Diff
    await workspaceTabLocator(page, 'Diff').click();
    await expect(workspaceTabLocator(page, 'Diff')).toHaveAttribute('aria-selected', 'true');
    await assertNoHorizontalOverflow(page, 'Tab Diff');

    // Backups
    await workspaceTabLocator(page, 'Backups').click();
    await expect(workspaceTabLocator(page, 'Backups')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByText('No backups yet')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'Tab Backups');

    // Server Admin
    await workspaceTabLocator(page, 'Server').click();
    await expect(workspaceTabLocator(page, 'Server')).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('tab', { name: /Processes/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /Variables/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /Status/ })).toBeVisible();
    await expect(page.getByRole('tab', { name: /Users/ })).toBeVisible();
    await expect(page.getByText('SELECT * FROM orders LIMIT 50')).toBeVisible();
    await assertNoHorizontalOverflow(page, 'Tab Server');

    // Toggle SQL Log open & closed on populated view.
    const sqlLogStrip = page.getByRole('region', { name: 'SQL activity log' });
    const stripToggle = sqlLogStrip.locator('button.act-toggle');
    await stripToggle.click();
    await expect(stripToggle).toHaveAttribute('aria-expanded', 'true');
    await stripToggle.click();
    await expect(stripToggle).toHaveAttribute('aria-expanded', 'false');
  });

  test('supports nested folder grouping, mode switching, inline SSH creation, and pre-save connection test (v5.1)', async ({ page }) => {
    const { byId, dbIds, shellIds } = buildSyntheticHandlers();
    const sshIds = readBindingCallIds('sshapi.ts');
    const saveConfigId = shellIds.get('SaveConfig');
    const listSshHostsId = sshIds.get('ListSSHHosts');
    const saveSshHostId = sshIds.get('SaveSSHHost');
    const testDraftId = dbIds.get('TestDBConnectionDraft');
    const listConnsId = dbIds.get('ListDBConnections');

    const groupedConns = [
      {
        id: 'conn-acme-staging',
        label: 'acme-app',
        engine: 'mysql',
        host: '127.0.0.1',
        port: 3307,
        username: 'acme',
        databaseName: 'acme_staging',
        filePath: '',
        sshHostId: 'ssh-bastion-1',
        tlsMode: 'require',
        env: 'staging',
        folder: 'Clients/Acme',
        readOnly: false,
        createdAt: '2026-12-23T00:00:00Z',
      },
      {
        id: 'conn-prod-core',
        label: 'prod-core',
        engine: 'postgres',
        host: 'db.internal',
        port: 5432,
        username: 'readonly',
        databaseName: 'core',
        filePath: '',
        sshHostId: '',
        tlsMode: 'verify-full',
        env: 'production',
        folder: 'Production',
        readOnly: true,
        createdAt: '2026-12-23T00:00:00Z',
      },
      {
        id: 'conn-local-mysql',
        label: 'local-mysql',
        engine: 'mysql',
        host: '127.0.0.1',
        port: 3306,
        username: 'root',
        databaseName: '',
        filePath: '',
        sshHostId: '',
        tlsMode: '',
        env: 'local',
        folder: '',
        readOnly: false,
        createdAt: '2026-12-23T00:00:00Z',
      },
    ];

    const sshHosts = [
      {
        id: 'ssh-bastion-1',
        label: 'prod-bastion',
        host: '203.0.113.10',
        port: 22,
        username: 'deploy',
        authType: 'key',
        keyPath: '~/.ssh/id_ed25519',
        secretRef: '',
        jumpHostId: '',
        env: 'staging',
        folder: '',
        forwardAgent: false,
      },
    ];

    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);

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
      if (payload.object === 0 && methodId === saveConfigId && args.length > 0) {
        data = args[0];
      } else if (payload.object === 0 && methodId === listConnsId) {
        data = groupedConns;
      } else if (payload.object === 0 && methodId === listSshHostsId) {
        data = sshHosts;
      } else if (payload.object === 0 && methodId === saveSshHostId && args[0]) {
        const created = { ...args[0], id: 'ssh-created-1', secretRef: args[1] ? 'keyring:ssh-created-1' : '' };
        sshHosts.push(created);
        data = created;
      } else if (payload.object === 0 && methodId === testDraftId && args[0]) {
        data = {
          ok: true,
          latencyMs: 14,
          serverVersion: 'MySQL 8.4.3',
          viaSsh: Boolean(args[0].sshHostId),
          tlsActive: args[0].tlsMode !== 'disable',
          message: '',
        };
      } else if (payload.object === 0 && byId.has(methodId)) {
        data = byId.get(methodId);
      }
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify(data),
      });
    });

    await page.evaluate(() => {
      window.wails = { invoke: () => {} };
    });

    await railButtonLocator(page, 'Databases').click();

    const sidebar = page.locator('aside.db-sidebar');
    // Folder grouping defaults: nested Clients -> Acme -> acme-app, Production -> prod-core, Ungrouped -> local-mysql.
    const clientsGroup = sidebar.locator('button.group-row', { hasText: 'Clients' });
    const acmeGroup = sidebar.locator('button.group-row', { hasText: 'Acme' });
    const prodGroup = sidebar.locator('button.group-row', { hasText: 'Production' });
    const ungroupedGroup = sidebar.locator('button.group-row', { hasText: 'Ungrouped' });
    await expect(clientsGroup).toBeVisible();
    await expect(acmeGroup).toBeVisible();
    await expect(prodGroup).toBeVisible();
    await expect(ungroupedGroup).toBeVisible();
    await expect(sidebar.getByText('acme-app', { exact: true })).toBeVisible();
    await expect(sidebar.getByText('SSH: prod-bastion')).toBeVisible();

    // Select SSH-tunneled connection and verify subtle toolbar metadata.
    await sidebar.getByText('acme-app', { exact: true }).click();
    await expect(page.locator('header, .wb-toolbar, .toolbar').getByText('via SSH: prod-bastion')).toBeVisible();

    // Capture grouped DB sidebar screenshots (dark & light themes).
    const root = page.locator('html');
    await runPaletteCommand(page, 'Theme: Dark');
    await expect(root).toHaveAttribute('data-resolved-theme', 'dark');
    await assertNoHorizontalOverflow(page, 'DB v5.1 groups dark 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'db-v51-groups-dark.png') });

    await runPaletteCommand(page, 'Theme: Light');
    await expect(root).toHaveAttribute('data-resolved-theme', 'light');
    await assertNoHorizontalOverflow(page, 'DB v5.1 groups light 1280x720');
    await page.screenshot({ path: path.join(screenshotDir, 'db-v51-groups-light.png') });

    // Collapse & expand nested folder.
    await runPaletteCommand(page, 'Theme: Dark');
    await clientsGroup.click();
    await expect(clientsGroup).toHaveAttribute('aria-expanded', 'false');
    await expect(sidebar.getByText('acme-app', { exact: true })).toHaveCount(0);
    await clientsGroup.click();
    await expect(clientsGroup).toHaveAttribute('aria-expanded', 'true');
    await expect(sidebar.getByText('acme-app', { exact: true })).toBeVisible();

    // Switch grouping modes: Env -> Flat -> Folder.
    await sidebar.getByRole('button', { name: 'Group by environment' }).click();
    await expect(sidebar.locator('button.group-row', { hasText: 'Staging' })).toBeVisible();
    await expect(sidebar.locator('button.group-row', { hasText: 'Production' })).toBeVisible();
    await expect(sidebar.locator('button.group-row', { hasText: 'Local' })).toBeVisible();

    await sidebar.getByRole('button', { name: 'Flat list' }).click();
    await expect(sidebar.locator('button.group-row')).toHaveCount(0);
    await expect(sidebar.getByText('acme-app', { exact: true })).toBeVisible();

    await sidebar.getByRole('button', { name: 'Group by folder' }).click();
    await expect(clientsGroup).toBeVisible();

    // Open New connection modal -> General (Folder / Group datalist) -> SSH Tunnel (Create & attach) -> Test connection.
    await sidebar.getByRole('button', { name: 'New connection' }).click();
    const dialog = page.getByRole('dialog', { name: 'New connection' });
    await expect(dialog).toBeVisible();

    const folderInput = dialog.locator('#db-conn-folder');
    await expect(folderInput).toBeVisible();
    const folderOptions = await dialog.locator('#db-conn-folders option').evaluateAll((els) => els.map((e) => e.getAttribute('value')));
    expect(folderOptions).toEqual(['Clients/Acme', 'Production']);

    await dialog.locator('#db-conn-label').fill('acme-analytics');
    await folderInput.fill('Clients/Acme');
    await dialog.locator('#db-conn-host').fill('127.0.0.1');

    // Switch to SSH Tunnel tab -> Create & attach inline host.
    await dialog.getByRole('tab', { name: /SSH Tunnel/ }).click();
    await dialog.getByRole('tab', { name: 'Create & attach' }).click();
    await dialog.locator('#db-ssh-label').fill('edge-bastion');
    await dialog.locator('#db-ssh-host').fill('198.51.100.7');
    await dialog.locator('#db-ssh-user').fill('ops');
    await dialog.getByRole('button', { name: 'Save & attach SSH host' }).click();

    await expect(dialog.getByRole('tab', { name: 'Saved SSH host' })).toHaveAttribute('aria-selected', 'true');
    await expect(dialog.getByText('edge-bastion', { exact: true })).toBeVisible();

    // Click pre-save Test connection and verify inline latency + server version banner.
    await dialog.getByRole('button', { name: 'Test connection' }).click();
    await expect(dialog.getByText(/Connected in 14 ms · MySQL 8\.4\.3 · via SSH: edge-bastion · TLS/)).toBeVisible();

    await page.screenshot({ path: path.join(screenshotDir, 'db-v51-dialog-dark.png') });
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });
});
