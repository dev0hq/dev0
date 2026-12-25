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

async function installWorktreeRuntime(page) {
  const sitesIds = readBindingCallIds('sitesapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const shellIds = readBindingCallIds('shellapi.ts');
  const wsIds = readBindingCallIds('workspacesapi.ts');

  const sites = [
    {
      name: 'billing',
      domain: 'billing.test',
      path: 'D:\\www\\billing',
      runtime: 'php',
      tlsEnabled: true,
      proxyPort: 0,
      git: { isRepo: true, branch: 'main', dirty: 0, summary: 'clean' },
    },
    {
      name: 'billing-feat-checkout',
      domain: 'feat-checkout.billing.test',
      path: 'D:\\www\\.worktrees\\billing-feat-checkout',
      runtime: 'php',
      tlsEnabled: true,
      proxyPort: 0,
      git: { isRepo: true, branch: 'feat/checkout', dirty: 1, summary: '1 modified' },
    },
  ];

  const stacks = [
    {
      id: 'wt-1',
      siteDomain: 'billing.test',
      branch: 'feat/checkout',
      slug: 'feat-checkout',
      domain: 'feat-checkout.billing.test',
      worktreePath: 'D:\\www\\.worktrees\\billing-feat-checkout',
      dbConnId: 'conn-local',
      clonedDb: 'billing_wt_feat_checkout',
      redisPrefix: 'feat_checkout_',
      tlsEnabled: true,
      status: 'active',
      createdAt: '2026-12-25T10:00:00Z',
    },
  ];

  const dbConns = [
    {
      id: 'conn-local',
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
      createdAt: '2026-12-25T09:00:00Z',
    },
    {
      id: 'conn-prod',
      label: 'billing-prod',
      engine: 'postgres',
      host: 'prod.internal',
      port: 5432,
      username: 'readonly',
      databaseName: 'billing',
      filePath: '',
      sshHostId: '',
      tlsMode: 'verify-full',
      env: 'production',
      folder: '',
      readOnly: true,
      createdAt: '2026-12-25T09:00:00Z',
    },
  ];

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(sitesIds, 'ListSites', sites);
  bind(sitesIds, 'ListWorktreeStacks', stacks);
  bind(sitesIds, 'GitListBranches', ['main', 'feat/checkout', 'feat/webhooks']);
  bind(sitesIds, 'GetPHPVersions', []);
  bind(sitesIds, 'ListEditors', []);
  bind(sitesIds, 'ReadSiteEnv', '');
  bind(dbIds, 'ListDBConnections', dbConns);
  bind(shellIds, 'GetEnv', {});
  bind(shellIds, 'GetUpdateStatus', { current: '7.0.0', latest: '7.0.0', available: false, status: 'idle', state: 'idle' });
  bind(shellIds, 'GetSecretsHealth', 'Windows Credential Manager');
  bind(wsIds, 'ActiveWorkspace', '');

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
      boot.sites = sites;
      if (boot.moduleData && typeof boot.moduleData === 'object') {
        boot.moduleData.sites = sites;
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(boot) });
      return;
    }
    let data = [];
    if (payload.object === 0 && methodId === saveConfigId && args.length > 0) {
      data = args[0];
    } else if (payload.object === 0 && byId.has(methodId)) {
      data = byId.get(methodId);
    }
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(data) });
  });

  await page.addInitScript(() => {
    window.wails = { invoke: () => {} };
  });
}

test.describe('Worktree Stacks v7 E2E', () => {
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

  test('renders worktree badges and filters sidebar to worktree stacks only', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorktreeRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    const sidebar = page.locator('aside.sites-sidebar');
    await expect(sidebar.getByText('billing.test', { exact: true })).toBeVisible();
    await expect(sidebar.getByText('feat-checkout.billing.test', { exact: true })).toBeVisible();
    await expect(sidebar.locator('.wt-badge', { hasText: '1 wt' })).toBeVisible();
    await expect(sidebar.locator('.wt-badge', { hasText: /^wt$/ })).toBeVisible();

    const filterGroup = sidebar.getByRole('group', { name: 'Filter sites by worktree stacks' });
    await filterGroup.getByRole('button', { name: /Worktrees \(1\)/ }).click();
    await expect(filterGroup.getByRole('button', { name: /Worktrees \(1\)/ })).toHaveAttribute('aria-pressed', 'true');
    await expect(sidebar.getByText('feat-checkout.billing.test', { exact: true })).toBeVisible();
    await expect(sidebar.getByText('billing.test', { exact: true })).toHaveCount(0);

    await filterGroup.getByRole('button', { name: /All \(2\)/ }).click();
    await expect(sidebar.getByText('billing.test', { exact: true })).toBeVisible();
  });

  test('opens Launch Worktree Stack dialog and previews slug domain & clone options', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorktreeRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await page.locator('aside.sites-sidebar').getByText('billing.test', { exact: true }).click();
    await page.getByRole('button', { name: 'Worktree', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: 'Launch Worktree Stack' });
    await expect(dialog).toBeVisible();
    await dialog.locator('#wt-stack-branch').fill('feat/checkout-v2');
    await expect(dialog.getByText('URL: https://feat-checkout-v2.billing.test')).toBeVisible();

    await dialog.getByLabel('Clone isolated database for this branch (non-prod only)').check();
    await expect(dialog.locator('#wt-stack-db-conn')).toBeVisible();
    await expect(dialog.locator('#wt-stack-redis-prefix')).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Launch stack' })).toBeEnabled();

    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });

  test('shows refusal banner and disables launch when a production DB connection is selected', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installWorktreeRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Sites').click();
    await page.locator('aside.sites-sidebar').getByText('billing.test', { exact: true }).click();
    await page.getByRole('button', { name: 'Worktree', exact: true }).click();

    const dialog = page.getByRole('dialog', { name: 'Launch Worktree Stack' });
    await expect(dialog).toBeVisible();
    await dialog.locator('#wt-stack-branch').fill('feat/prod-guard');
    await dialog.getByLabel('Clone isolated database for this branch (non-prod only)').check();

    await dialog.locator('#wt-stack-db-conn').click();
    const prodOption = page.getByRole('option', { name: /billing-prod.*\[PROD — refused\]/ });
    await expect(prodOption).toBeVisible();
    await prodOption.click();

    const alert = dialog.getByRole('alert');
    await expect(alert).toBeVisible();
    await expect(alert).toContainText('Refusing to clone database from production connection');
    await expect(alert).toContainText('billing-prod');
    await expect(dialog.getByRole('button', { name: 'Launch stack' })).toBeDisabled();

    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
  });
});
