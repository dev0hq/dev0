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

async function installReviewsRuntime(page) {
  const shellIds = readBindingCallIds('shellapi.ts');
  const reviewsIds = readBindingCallIds('reviewsapi.ts');
  const sitesIds = readBindingCallIds('sitesapi.ts');

  const account = {
    id: 'gh-1',
    provider: 'github',
    label: 'GitHub',
    baseUrl: 'https://github.com',
    username: 'dev0-bot',
  };

  const pr = {
    id: 'dev0hq/dev0#42',
    number: 42,
    title: 'ci: shard fuzz matrix to 4 workers',
    repo: 'dev0hq/dev0',
    author: 'octocat',
    state: 'open',
    draft: false,
    ciStatus: 'failure',
    headBranch: 'ci/shard-fuzz',
    baseBranch: 'main',
    webUrl: 'https://github.com/dev0hq/dev0/pull/42',
    updatedAt: '2026-12-26T08:00:00Z',
    accountId: 'gh-1',
    provider: 'github',
    scope: 'all',
  };

  const checksSummary = {
    headSha: 'abc1234',
    status: 'failure',
    passedCount: 2,
    failedCount: 1,
    pendingCount: 0,
    runs: [
      { id: 'run-1', name: 'frontend', status: 'completed', conclusion: 'success', annotationsCount: 0 },
      { id: 'run-2', name: 'verify-windows', status: 'completed', conclusion: 'failure', annotationsCount: 1, summary: '1 test failed' },
      { id: 'run-3', name: 'verify-cross-platform', status: 'completed', conclusion: 'success', annotationsCount: 0 },
    ],
    annotations: [
      { checkName: 'verify-windows', path: 'internal/db/fuzz_v8_test.go', startLine: 12, endLine: 12, level: 'failure', message: 'unexpected nil panic' },
    ],
  };

  const byId = new Map();
  const bind = (map, name, value) => {
    const id = map.get(name);
    if (id !== undefined) byId.set(id, value);
  };

  bind(shellIds, 'GetEnv', {});
  bind(sitesIds, 'ListSites', []);
  bind(reviewsIds, 'RegisteredGitProviders', ['github', 'gitlab', 'bitbucket', 'gitea', 'azuredevops']);
  bind(reviewsIds, 'ListGitAccounts', [account]);
  bind(reviewsIds, 'ListPullRequests', [pr]);
  bind(reviewsIds, 'ListPullRequestsDetailed', { items: [pr], page: 1, hasMore: false });
  bind(reviewsIds, 'ListPullRequestsCursor', { items: [pr], nextCursor: '', hasMore: false });
  bind(reviewsIds, 'ListCachedPullRequests', { items: [pr], nextCursor: '', hasMore: false });
  bind(reviewsIds, 'GetPullRequestDiff', [
    { path: '.github/workflows/fuzz.yml', status: 'modified', additions: 20, deletions: 5, patch: '@@ -1,3 +1,3 @@\n-old\n+new\n' },
  ]);
  bind(reviewsIds, 'GetPullRequestThread', { comments: [], threads: [] });
  bind(reviewsIds, 'GetPRChecks', checksSummary);
  bind(reviewsIds, 'ListPRCheckAnnotations', checksSummary.annotations);
  bind(reviewsIds, 'GetReviewCapabilities', {
    supportsChecks: true,
    supportsAnnotations: true,
    supportsResolveThread: true,
    supportsBatchReview: true,
  });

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

test.describe('Reviews CI Checks & Annotations E2E', () => {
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

  test('renders pull request list and scope switcher', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installReviewsRuntime(page);

    await railButtonLocator(page, 'Reviews').click();
    await expect(page.getByRole('tablist', { name: 'Pull request scope' })).toBeVisible();
    await expect(page.getByText('ci: shard fuzz matrix to 4 workers')).toBeVisible();
  });

  test('opens structured CI Checks panel and expands run annotations', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installReviewsRuntime(page);

    await railButtonLocator(page, 'Reviews').click();
    await page.getByRole('button', { name: 'Diff', exact: true }).click();
    const viewTabs = page.getByRole('tablist', { name: 'Pull request view mode' });
    await expect(viewTabs).toBeVisible();
    await viewTabs.getByRole('tab', { name: /Checks/i }).click();

    await expect(page.getByText('2 passed · 1 failed · 0 pending')).toBeVisible();
    await page.getByRole('button', { name: /verify-windows/i }).click();
    await expect(page.getByText('unexpected nil panic')).toBeVisible();
  });

  test('switches between Files and Conversation PR view tabs cleanly', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await waitForAppBoot(page);
    await installReviewsRuntime(page);

    await railButtonLocator(page, 'Reviews').click();
    await page.getByRole('button', { name: 'Diff', exact: true }).click();
    const viewTabs = page.getByRole('tablist', { name: 'Pull request view mode' });

    await viewTabs.getByRole('tab', { name: /Files \(1\)/i }).click();
    await expect(page.getByText('.github/workflows/fuzz.yml')).toBeVisible();

    await viewTabs.getByRole('tab', { name: /Conversation/i }).click();
    await expect(page.locator('.fatal')).toHaveCount(0);
  });
});
