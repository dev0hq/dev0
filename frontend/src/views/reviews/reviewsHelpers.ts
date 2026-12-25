import type { UiMenuItem } from '../../components/ui';
import type { DiffFile, GitAccount, PullRequest, Site } from '../../lib/types';
import type { WorktreeStack } from '../../modules/sites/api';

export function buildPRMenuItems(
  pr: PullRequest,
  matchedSite: Site | null,
  stack: WorktreeStack | null,
  handlers: {
    onOpenCILogs: (pr: PullRequest) => void;
    onRequestWorktreeCheckout?: (pr: PullRequest) => void;
    onLaunchStack?: (pr: PullRequest) => void;
    onTeardownStack?: (stack: WorktreeStack) => void;
    onCopyText: (text: string, okMsg: string) => void;
    onOpenInBrowser: (pr: PullRequest) => void;
  },
): UiMenuItem[] {
  const items: UiMenuItem[] = [
    { id: 'ci-logs', label: 'View CI logs', icon: 'terminal', onSelect: () => handlers.onOpenCILogs(pr) },
  ];
  if (matchedSite && pr.headBranch && handlers.onRequestWorktreeCheckout) {
    items.push({
      id: 'checkout-worktree',
      label: 'Checkout in new worktree…',
      icon: 'git-branch',
      onSelect: () => handlers.onRequestWorktreeCheckout?.(pr),
    });
  }
  if (stack && handlers.onTeardownStack) {
    items.push({
      id: 'teardown-stack',
      label: `Teardown stack (${stack.domain})…`,
      icon: 'trash',
      danger: true,
      onSelect: () => handlers.onTeardownStack?.(stack),
    });
  } else if (matchedSite && pr.headBranch && handlers.onLaunchStack) {
    items.push({
      id: 'launch-stack',
      label: 'Launch worktree stack…',
      icon: 'layers',
      onSelect: () => handlers.onLaunchStack?.(pr),
    });
  }
  if (pr.webUrl) {
    items.push({
      id: 'copy-url',
      label: 'Copy URL',
      icon: 'copy',
      onSelect: () => handlers.onCopyText(pr.webUrl, 'Copied PR URL'),
    });
  }
  if (pr.headBranch) {
    items.push({
      id: 'copy-branch',
      label: 'Copy branch',
      icon: 'git-branch',
      onSelect: () => handlers.onCopyText(pr.headBranch, 'Copied branch'),
    });
  }
  if (items.length > 0 && pr.webUrl) {
    items.push({ id: 'sep-open', kind: 'separator' });
    items.push({
      id: 'open',
      label: 'Open in browser',
      icon: 'external',
      onSelect: () => handlers.onOpenInBrowser(pr),
    });
  }
  return items;
}

export const PATCH_PREVIEW_LIMIT = 32 * 1024;
export const ALL_ACCOUNTS = '__all__';

export type ReviewScope = 'all' | 'authored' | 'review';
export type ReviewFilterCI = 'all' | 'success' | 'pending' | 'failed';
export type ReviewSortBy = 'updated' | 'title';
export type MergeMethod = 'merge' | 'squash' | 'rebase';

export interface AccountFetchError {
  accountId: string;
  label: string;
  message: string;
}

export function parseAccountFetchErrors(
  errors: string[],
  accounts: Pick<GitAccount, 'id' | 'label'>[],
): AccountFetchError[] {
  return errors.map((raw) => {
    const match = accounts.find((a) => a.label && raw.startsWith(`${a.label}: `));
    if (match) {
      return {
        accountId: match.id,
        label: match.label,
        message: raw.slice(match.label.length + 2).trim() || raw,
      };
    }
    return { accountId: '', label: '', message: raw };
  });
}

export interface ScopeErrorState {
  accountId: string;
  provider: string;
  message: string;
}

export interface DirtyCheckoutTarget {
  pr: PullRequest;
  site: Site;
}

export interface WorktreeCleanupTarget {
  repoDir: string;
  siteDomain: string;
  branch: string;
  worktreePath: string;
}

export function filterAndSortPRs(
  prs: PullRequest[],
  opts: {
    searchQuery: string;
    filterAccountId: string;
    filterCI: ReviewFilterCI;
    hideDrafts: boolean;
    sortBy: ReviewSortBy;
  },
): PullRequest[] {
  const q = opts.searchQuery.trim().toLowerCase();
  const list = prs.filter((pr) => {
    if (opts.hideDrafts && pr.draft) return false;
    if (opts.filterAccountId && pr.accountId !== opts.filterAccountId) return false;
    if (opts.filterCI !== 'all') {
      const st = pr.ciStatus.toLowerCase();
      if (opts.filterCI === 'failed' && st !== 'failed' && st !== 'failure' && st !== 'error') return false;
      if (opts.filterCI === 'pending' && st !== 'pending' && st !== 'running' && st !== 'queued') return false;
      if (opts.filterCI === 'success' && st !== 'success' && st !== 'passed') return false;
    }
    if (!q) return true;
    return (
      pr.title.toLowerCase().includes(q) ||
      pr.repo.toLowerCase().includes(q) ||
      pr.author.toLowerCase().includes(q) ||
      pr.headBranch.toLowerCase().includes(q) ||
      String(pr.number).includes(q)
    );
  });
  return opts.sortBy === 'title'
    ? [...list].sort((a, b) => a.title.localeCompare(b.title))
    : [...list].sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
}

export interface IndexedDiffItem {
  df: DiffFile;
  key: string;
  counts: { adds: number; dels: number };
}

export function providerLabel(p: string): string {
  switch (p.toLowerCase()) {
    case 'github':
      return 'GitHub';
    case 'gitlab':
      return 'GitLab (or self-hosted)';
    case 'bitbucket':
      return 'Bitbucket Cloud';
    case 'gitea':
      return 'Gitea';
    case 'forgejo':
      return 'Forgejo';
    case 'azuredevops':
      return 'Azure DevOps';
    default:
      return p;
  }
}

export function defaultBaseUrlForProvider(p: string): string {
  switch (p.toLowerCase()) {
    case 'github':
      return 'https://api.github.com';
    case 'gitlab':
      return 'https://gitlab.com';
    case 'bitbucket':
      return 'https://api.bitbucket.org/2.0';
    case 'azuredevops':
      return 'https://dev.azure.com/';
    default:
      return '';
  }
}

export function baseUrlPlaceholderForProvider(p: string): string {
  switch (p.toLowerCase()) {
    case 'gitlab':
      return 'https://gitlab.com';
    case 'bitbucket':
      return 'https://api.bitbucket.org/2.0';
    case 'gitea':
      return 'https://gitea.example.com';
    case 'forgejo':
      return 'https://forgejo.example.com';
    case 'azuredevops':
      return 'https://dev.azure.com/your-org';
    default:
      return 'https://api.github.com';
  }
}

export function patPlaceholderForProvider(p: string): string {
  switch (p.toLowerCase()) {
    case 'gitlab':
      return 'read_api (or api for writes)';
    case 'bitbucket':
      return 'pullrequest:read (or :write)';
    case 'gitea':
    case 'forgejo':
      return 'read:repository (or write:repository)';
    case 'azuredevops':
      return 'Code: Read (or Read & write)';
    default:
      return 'Pull requests: read';
  }
}

export function normalizeRepoSlug(raw: string): string {
  let s = raw.trim().toLowerCase();
  if (!s) return '';
  // git@host:owner/repo(.git)
  const scpMatch = s.match(/^[^@/\s]+@[^:\s]+:(.+)$/);
  if (scpMatch) {
    s = scpMatch[1];
  } else if (/^[a-z]+:\/\//.test(s)) {
    try {
      s = new URL(s).pathname;
    } catch {
      // Keep raw string fallback.
    }
  }
  return s
    .replace(/^\/+/, '')
    .replace(/\/+$/, '')
    .replace(/\.git$/i, '');
}

export function ciDotTone(status: string): 'ok' | 'warn' | 'err' | 'off' {
  const st = status.toLowerCase();
  if (st === 'success' || st === 'passed') return 'ok';
  if (st === 'pending' || st === 'running' || st === 'queued') return 'warn';
  if (st === 'failed' || st === 'failure' || st === 'error') return 'err';
  return 'off';
}

export function formatRelativeTime(raw: string): string {
  if (!raw) return '';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return raw;
  const diffSec = Math.max(0, Math.floor((Date.now() - d.getTime()) / 1000));
  if (diffSec < 60) return `${diffSec}s ago`;
  const mins = Math.floor(diffSec / 60);
  if (mins < 60) return `${mins}m ago`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 48) return `${hrs}h ago`;
  return `${Math.floor(hrs / 24)}d ago`;
}

const diffCountsCache = new WeakMap<DiffFile, { adds: number; dels: number }>();

export function diffCounts(df: DiffFile): { adds: number; dels: number } {
  const cached = diffCountsCache.get(df);
  if (cached) return cached;
  const patch = df.patch || '';
  let adds = 0;
  let dels = 0;
  if (patch) {
    let start = 0;
    const len = patch.length;
    while (start < len) {
      const nl = patch.indexOf('\n', start);
      const end = nl === -1 ? len : nl;
      const ch = patch.charCodeAt(start);
      if (
        ch === 43 /* '+' */ &&
        !(end - start >= 3 && patch.charCodeAt(start + 1) === 43 && patch.charCodeAt(start + 2) === 43)
      ) {
        adds++;
      } else if (
        ch === 45 /* '-' */ &&
        !(end - start >= 3 && patch.charCodeAt(start + 1) === 45 && patch.charCodeAt(start + 2) === 45)
      ) {
        dels++;
      }
      start = nl === -1 ? len : nl + 1;
    }
  }
  const out = { adds, dels };
  diffCountsCache.set(df, out);
  return out;
}

export function diffKey(df: DiffFile, idx: number): string {
  return `${df.path}:${idx}`;
}

export function isScopeDeniedMessage(raw: string): boolean {
  const low = raw.toLowerCase();
  return (
    low.includes('http 403') ||
    low.includes('missing required scope') ||
    low.includes('insufficient token') ||
    low.includes('insufficient_scope') ||
    low.includes('resource not accessible by personal access token')
  );
}

export function scopeHintForProvider(prov: string): string {
  switch (prov.toLowerCase()) {
    case 'gitlab':
      return 'Use "read_api" to list MRs, or "api" to approve, comment, request changes, or merge. Base URL /api/v4 is auto-normalized.';
    case 'bitbucket':
      return 'Rotate this account token with "pullrequest:write" to approve, comment, request changes, or merge PRs.';
    case 'gitea':
    case 'forgejo':
      return 'Rotate this account token with "write:repository" and "write:issue" scopes for review write actions.';
    case 'azuredevops':
      return 'Rotate this account PAT with "Code (Read & write)" and "Pull Request Threads (Read & write)" scopes.';
    default:
      return 'Rotate this account PAT with classic "repo" scope or fine-grained "Pull requests: Read & write" (plus "Contents: Read & write" to merge and "Actions/Checks: Read" for CI logs).';
  }
}

export function isAllowedGitBaseURL(raw: string): boolean {
  let parsed: URL;
  try {
    parsed = new URL(raw.trim());
  } catch {
    return false;
  }
  if (parsed.protocol === 'https:') return true;
  if (parsed.protocol === 'http:') {
    const host = parsed.hostname.toLowerCase();
    return host === '127.0.0.1' || host === 'localhost' || host === '[::1]' || host === '::1';
  }
  return false;
}
