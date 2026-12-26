import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildPRMenuItems,
  ciDotTone,
  diffCounts,
  diffKey,
  filterAndSortPRs,
  isAllowedGitBaseURL,
  isScopeDeniedMessage,
  normalizeRepoSlug,
  parseAccountFetchErrors,
  providerLabel,
} from './reviewsHelpers.ts';

test('parseAccountFetchErrors matches account label prefixes', () => {
  const parsed = parseAccountFetchErrors(
    ['Work GH: HTTP 403 forbidden', 'Generic network timeout'],
    [{ id: 'acc-1', label: 'Work GH' }],
  );
  assert.deepEqual(parsed, [
    { accountId: 'acc-1', label: 'Work GH', message: 'HTTP 403 forbidden' },
    { accountId: '', label: '', message: 'Generic network timeout' },
  ]);
});

test('filterAndSortPRs applies draft, account, CI, search, and sort rules', () => {
  const prs = [
    {
      id: '1',
      number: 12,
      title: 'Zebra fix',
      repo: 'org/app',
      author: 'alice',
      headBranch: 'fix/zebra',
      accountId: 'a1',
      draft: false,
      ciStatus: 'failure',
      updatedAt: '2026-01-01T10:00:00Z',
    },
    {
      id: '2',
      number: 13,
      title: 'Alpha feat',
      repo: 'org/app',
      author: 'bob',
      headBranch: 'feat/alpha',
      accountId: 'a1',
      draft: true,
      ciStatus: 'success',
      updatedAt: '2026-01-02T10:00:00Z',
    },
    {
      id: '3',
      number: 14,
      title: 'Beta chore',
      repo: 'org/api',
      author: 'carol',
      headBranch: 'chore/beta',
      accountId: 'a2',
      draft: false,
      ciStatus: 'pending',
      updatedAt: '2026-01-03T10:00:00Z',
    },
  ] as never;

  const noDrafts = filterAndSortPRs(prs, {
    searchQuery: '',
    filterAccountId: '',
    filterCI: 'all',
    hideDrafts: true,
    sortBy: 'title',
  });
  assert.deepEqual(
    noDrafts.map((p) => p.id),
    ['3', '1'],
  );

  const failed = filterAndSortPRs(prs, {
    searchQuery: '12',
    filterAccountId: 'a1',
    filterCI: 'failed',
    hideDrafts: true,
    sortBy: 'updated',
  });
  assert.deepEqual(
    failed.map((p) => p.id),
    ['1'],
  );
});

test('normalizeRepoSlug handles SCP, HTTPS, and .git suffixes', () => {
  assert.equal(normalizeRepoSlug('git@github.com:Dev0HQ/dev0.git'), 'dev0hq/dev0');
  assert.equal(normalizeRepoSlug('https://gitlab.com/group/sub/repo.git/'), 'group/sub/repo');
  assert.equal(normalizeRepoSlug('  '), '');
});

test('diffCounts ignores +++ / --- headers and caches per DiffFile', () => {
  const df = {
    path: 'src/a.ts',
    patch: '--- a/src/a.ts\n+++ b/src/a.ts\n@@ -1,2 +1,3 @@\n-old\n+new1\n+new2\n',
  };
  assert.deepEqual(diffCounts(df as never), { adds: 2, dels: 1 });
  assert.equal(diffKey(df as never, 4), 'src/a.ts:4');
});

test('isAllowedGitBaseURL allows HTTPS and loopback HTTP only', () => {
  assert.equal(isAllowedGitBaseURL('https://api.github.com'), true);
  assert.equal(isAllowedGitBaseURL('http://127.0.0.1:3000'), true);
  assert.equal(isAllowedGitBaseURL('http://localhost:8080'), true);
  assert.equal(isAllowedGitBaseURL('http://example.com'), false);
  assert.equal(isAllowedGitBaseURL('ftp://example.com'), false);
  assert.equal(isAllowedGitBaseURL('not a url'), false);
});

test('ciDotTone, providerLabel, isScopeDeniedMessage, and buildPRMenuItems work cleanly', () => {
  assert.equal(ciDotTone('passed'), 'ok');
  assert.equal(ciDotTone('queued'), 'warn');
  assert.equal(ciDotTone('error'), 'err');
  assert.equal(ciDotTone('none'), 'off');
  assert.equal(providerLabel('forgejo'), 'Forgejo');
  assert.equal(isScopeDeniedMessage('GitHub HTTP 403 insufficient_scope'), true);
  assert.equal(isScopeDeniedMessage('timeout'), false);

  const items = buildPRMenuItems(
    { webUrl: 'https://github.com/a/b/pull/1', headBranch: 'feat/x' } as never,
    { domain: 'app.test' } as never,
    null,
    {
      onOpenCILogs: () => {},
      onRequestWorktreeCheckout: () => {},
      onLaunchStack: () => {},
      onCopyText: () => {},
      onOpenInBrowser: () => {},
    },
  );
  assert.ok(items.some((i) => i.id === 'launch-stack'));
  assert.ok(items.some((i) => i.id === 'checkout-worktree'));
  assert.ok(items.some((i) => i.id === 'open'));
});

test('normalizeRepoSlug strips trailing slashes without crashing on invalid URLs', () => {
  assert.equal(normalizeRepoSlug('https://[::1/bad.git'), 'https://[::1/bad');
  assert.equal(normalizeRepoSlug('Owner/Repo///'), 'owner/repo');
});

test('diffCounts handles empty patch and caches same object result', () => {
  const df = { path: 'empty.txt', patch: '' } as never;
  const a = diffCounts(df);
  const b = diffCounts(df);
  assert.deepEqual(a, { adds: 0, dels: 0 });
  assert.equal(a, b);
});

test('filterAndSortPRs matches pending and success CI states cleanly', () => {
  const prs = [
    {
      id: '1',
      number: 1,
      title: 'A',
      repo: 'r',
      author: 'a',
      headBranch: 'b',
      accountId: 'x',
      draft: false,
      ciStatus: 'running',
      updatedAt: '1',
    },
    {
      id: '2',
      number: 2,
      title: 'B',
      repo: 'r',
      author: 'a',
      headBranch: 'b',
      accountId: 'x',
      draft: false,
      ciStatus: 'passed',
      updatedAt: '2',
    },
  ] as never;
  assert.deepEqual(
    filterAndSortPRs(prs, {
      searchQuery: '',
      filterAccountId: '',
      filterCI: 'pending',
      hideDrafts: false,
      sortBy: 'updated',
    }).map((p) => p.id),
    ['1'],
  );
  assert.deepEqual(
    filterAndSortPRs(prs, {
      searchQuery: '',
      filterAccountId: '',
      filterCI: 'success',
      hideDrafts: false,
      sortBy: 'updated',
    }).map((p) => p.id),
    ['2'],
  );
});

test('providerLabel falls back to raw provider string for unknown values', () => {
  assert.equal(providerLabel('azuredevops'), 'Azure DevOps');
  assert.equal(providerLabel('customforge'), 'customforge');
});
