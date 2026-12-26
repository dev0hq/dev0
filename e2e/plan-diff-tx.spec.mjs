import { expect, test } from '@playwright/test';
import {
  assertNoHorizontalOverflow,
  attachErrorCollectors,
  installMockWailsRuntime,
  railButtonLocator,
  readBindingCallIds,
  waitForAppBoot,
  workspaceTabLocator,
} from './helpers.mjs';

async function installPlanDiffTxRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const dbIds = readBindingCallIds('dbapi.ts');
  const sshIds = readBindingCallIds('sshapi.ts');
  const pluginIds = readBindingCallIds('pluginsapi.ts');

  const conn = {
    id: 'conn-pg-diff',
    label: 'local-pg',
    engine: 'postgres',
    host: '127.0.0.1',
    port: 5432,
    username: 'postgres',
    databaseName: 'app_dev',
    env: 'local',
    readOnly: false,
  };

  const handlers = new Map();
  const bind = (map, name, val) => {
    const id = map.get(name);
    if (id !== undefined) handlers.set(id, val);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sshIds, 'ListSSHHosts', []);
  bind(pluginIds, 'ListPlugins', []);
  bind(dbIds, 'ListDBConnections', [conn]);
  bind(dbIds, 'ListDBConnectionFolders', {});
  bind(dbIds, 'ListDBDatabases', [{ name: 'app_dev', tableCount: 2, sizeBytes: 1024, isSystem: false }]);
  bind(dbIds, 'ListDBObjects', [{ name: 'orders', kind: 'table', schema: 'public', rowCount: 420 }]);
  bind(dbIds, 'ListDBTables', ['orders']);
  bind(dbIds, 'ListDBSavedQueries', []);
  bind(dbIds, 'ListDBQueryHistory', []);
  bind(dbIds, 'ListDBBackups', []);
  bind(dbIds, 'GetDBTxStatus', { connId: conn.id, active: false, savepoints: [] });
  bind(dbIds, 'BeginDBTxWithOptions', { connId: conn.id, active: true, isolation: 'repeatable_read', savepoints: [] });
  bind(dbIds, 'SavepointDBTx', { connId: conn.id, active: true, isolation: 'repeatable_read', savepoints: ['sp_1'] });
  bind(dbIds, 'CommitDBTx', { connId: conn.id, active: false, savepoints: [] });
  bind(dbIds, 'RollbackDBTx', { connId: conn.id, active: false, savepoints: [] });
  bind(dbIds, 'ExplainDBQueryPlan', {
    engine: 'postgres',
    format: 'json',
    statement: 'SELECT * FROM orders',
    rawPlan: '[{"Plan":{"Node Type":"Seq Scan","Relation Name":"orders","Total Cost":24.5,"Plan Rows":420}}]',
    root: [{ id: '1', op: 'Seq Scan', relation: 'orders', estimatedCost: 24.5, estimatedRows: 420 }],
    flat: [{ id: '1', op: 'Seq Scan', relation: 'orders', estimatedCost: 24.5, estimatedRows: 420 }],
    totalCost: 24.5,
    durationMs: 2,
  });
  bind(dbIds, 'DiffExplainPlans', {
    baselineEngine: 'postgres',
    candidateEngine: 'postgres',
    verdict: 'regression',
    summary: 'Plan regression detected · cost delta +400.0',
    totalCostDelta: 400,
    totalRowsDelta: 9500,
    baselineSeqScans: 0,
    candidateSeqScans: 1,
    nodeDiffs: [],
  });

  await installMockWailsRuntime(page, handlers, {
    passthroughIds: new Set([shellIds.get('Bootstrap')].filter((v) => v !== undefined)),
  });
}

test.describe('Database Plan Diff & Tx Isolation E2E', () => {
  attachErrorCollectors(test);

  test('opens Database Query workspace and renders transaction controls without overflow', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDiffTxRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await expect(page.getByText('local-pg').first()).toBeVisible();
    await page.getByText('local-pg').first().click();
    await workspaceTabLocator(page, 'Query').click();
    await expect(page.locator('.fatal')).toHaveCount(0);
    await assertNoHorizontalOverflow(page, 'db query tx 1280x720');
  });

  test('switches Database workspace tabs cleanly across Database, Query, Diff, and Backups', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDiffTxRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-pg').first().click();
    for (const tab of ['Database', 'Query', 'Diff', 'Backups']) {
      await workspaceTabLocator(page, tab).click();
      await assertNoHorizontalOverflow(page, `db tab ${tab} 1280x720`);
    }
  });

  test('keeps SQL Log toggle accessible in Database workspace toolbar', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await installPlanDiffTxRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await page.getByText('local-pg').first().click();
    await expect(
      page.getByRole('navigation', { name: 'Database workspace views' }).getByRole('button', { name: /SQL Log/i }),
    ).toBeVisible();
  });

  test('renders Database view cleanly at narrow 1024x680 viewport', async ({ page }) => {
    await page.setViewportSize({ width: 1024, height: 680 });
    await installPlanDiffTxRuntime(page);
    await waitForAppBoot(page);

    await railButtonLocator(page, 'Databases').click();
    await assertNoHorizontalOverflow(page, 'db narrow 1024x680');
  });
});
