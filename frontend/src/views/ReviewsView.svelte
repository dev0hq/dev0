<script lang="ts">
  import { onMount } from 'svelte';
  import ConfirmModal from '../components/ConfirmModal.svelte';
  import Icon from '../components/Icon.svelte';
  import {
    UiAlertDialog,
    UiButton,
    UiCodeEditor,
    UiDialog,
    UiDropdownMenu,
    UiEmptyState,
    UiFormField,
    UiSelect,
    UiSplitPane,
    UiStatusDot,
    UiTabs,
    UiToolbar,
    type UiMenuItem,
    type UiSelectItem,
    type UiTabItem,
  } from '../components/ui';
  import { coreApi } from '../lib/coreApi';
  import { cachedFetch, invalidateCache } from '../lib/ttlCache';
  import { reviewsApi, type ReviewCapabilities } from '../modules/reviews/api';
  import { copyText } from '../lib/ui';
  import type { DiffFile, GitAccount, PullRequest, Site } from '../lib/types';

  interface Props {
    sites: Site[];
    onLog: (source: string, level: string, message: string) => void;
    onSitesChanged?: () => void;
  }

  const PATCH_PREVIEW_LIMIT = 32 * 1024;
  const ALL_ACCOUNTS = '__all__';

  let { sites, onLog, onSitesChanged }: Props = $props();
  let accounts = $state.raw<GitAccount[]>([]);
  let providers = $state.raw<string[]>(['github', 'gitlab', 'bitbucket', 'gitea', 'forgejo', 'azuredevops']);
  let prs = $state.raw<PullRequest[]>([]);
  let prPage = $state(1);
  let diffs = $state.raw<DiffFile[]>([]);
  let scope = $state<'authored' | 'review'>('authored');
  let selectedPR = $state.raw<PullRequest | null>(null);
  let expandedDiffs = $state<Record<string, boolean>>({});
  let fullPatchDiffs = $state<Record<string, boolean>>({});
  let diffFilter = $state('');

  let loadingAccounts = $state(false);
  let loadingPRs = $state(false);
  let loadingDiff = $state(false);
  let errMsg = $state('');
  let okMsg = $state('');
  let scopeErr = $state<{ accountId: string; provider: string; message: string } | null>(null);
  let formErr = $state('');
  let removeTarget = $state<GitAccount | null>(null);
  let dirtyCheckoutTarget = $state<{ pr: PullRequest; site: Site } | null>(null);
  let checkingOutId = $state('');

  let capabilities = $state.raw<ReviewCapabilities | null>(null);
  let actionBusy = $state('');
  let approveDialogOpen = $state(false);
  let approveBody = $state('');
  let requestChangesDialogOpen = $state(false);
  let requestChangesBody = $state('');
  let requestChangesErr = $state('');
  let commentDialogOpen = $state(false);
  let commentBody = $state('');
  let commentErr = $state('');
  let mergeDialogOpen = $state(false);
  let mergeMethod = $state<'merge' | 'squash' | 'rebase'>('merge');
  let ciLogsDialogOpen = $state(false);
  let ciLogsTarget = $state.raw<PullRequest | null>(null);
  let ciLogsText = $state('');
  let ciLogsLoading = $state(false);
  let ciLogsErr = $state('');

  let searchQuery = $state('');
  let filterAccountId = $state('');
  let filterCI = $state<'all' | 'success' | 'pending' | 'failed'>('all');
  let hideDrafts = $state(false);
  let sortBy = $state<'updated' | 'title'>('updated');
  let showPAT = $state(false);

  let accountsDialogOpen = $state(false);
  let formOpen = $state(false);
  let editingAcctId = $state('');
  let provider = $state<string>('github');
  let label = $state('');
  let baseUrl = $state('https://api.github.com');
  let pat = $state('');
  let labelInputEl: HTMLInputElement | undefined = $state();

  let prsSeq = 0;
  let diffSeq = 0;
  let capSeq = 0;
  let ciLogsSeq = 0;

  const mergeMethodItems: UiSelectItem[] = [
    { value: 'merge', label: 'Create a merge commit' },
    { value: 'squash', label: 'Squash and merge' },
    { value: 'rebase', label: 'Rebase and merge' },
  ];

  const anyActionDialogOpen = $derived(
    approveDialogOpen || requestChangesDialogOpen || commentDialogOpen || mergeDialogOpen || ciLogsDialogOpen,
  );

  const scopeTabItems = $derived<UiTabItem[]>([
    { id: 'authored', label: 'Authored', disabled: loadingPRs },
    { id: 'review', label: 'Awaiting review', disabled: loadingPRs },
  ]);

  const ciSelectItems: UiSelectItem[] = [
    { value: 'all', label: 'All CI' },
    { value: 'success', label: 'Success' },
    { value: 'pending', label: 'Pending' },
    { value: 'failed', label: 'Failed' },
  ];

  const sortSelectItems: UiSelectItem[] = [
    { value: 'updated', label: 'Sort: Updated' },
    { value: 'title', label: 'Sort: Title' },
  ];

  const accountSelectItems = $derived<UiSelectItem[]>([
    { value: ALL_ACCOUNTS, label: 'All accounts' },
    ...accounts.map((a) => ({ value: a.id, label: a.label })),
  ]);

  function providerLabel(p: string): string {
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

  function defaultBaseUrlForProvider(p: string): string {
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

  function baseUrlPlaceholderForProvider(p: string): string {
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

  function patPlaceholderForProvider(p: string): string {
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

  const providerSelectItems = $derived<UiSelectItem[]>(
    providers.map((p) => ({
      value: p,
      label: providerLabel(p),
    })),
  );

  const toolbarMenuItems = $derived<UiMenuItem[]>([
    { id: 'accounts', label: 'Manage accounts', icon: 'key', onSelect: openAccountsDialog },
    {
      id: 'refresh',
      label: 'Refresh inbox',
      icon: 'refresh',
      disabled: loadingAccounts || loadingPRs,
      onSelect: () => void refresh(true),
    },
  ]);

  function normalizeRepoSlug(raw: string): string {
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

  const siteByRemoteSlug = $derived.by(() => {
    const map = new Map<string, Site>();
    for (const s of sites) {
      if (!s.git.remote) continue;
      const slug = normalizeRepoSlug(s.git.remote);
      if (slug && !map.has(slug)) map.set(slug, s);
    }
    return map;
  });

  const matchedSiteByPR = $derived.by(() => {
    const map = new Map<string, Site | null>();
    const bySlug = siteByRemoteSlug;
    for (const pr of prs) {
      const repoNorm = normalizeRepoSlug(pr.repo);
      map.set(pr.id, repoNorm ? (bySlug.get(repoNorm) ?? null) : null);
    }
    return map;
  });

  function ciDotTone(status: string): 'ok' | 'warn' | 'err' | 'off' {
    const st = status.toLowerCase();
    if (st === 'success' || st === 'passed') return 'ok';
    if (st === 'pending' || st === 'running' || st === 'queued') return 'warn';
    if (st === 'failed' || st === 'failure' || st === 'error') return 'err';
    return 'off';
  }

  function formatRelativeTime(raw: string): string {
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

  function diffCounts(df: DiffFile): { adds: number; dels: number } {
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

  function diffKey(df: DiffFile, idx: number): string {
    return `${df.path}:${idx}`;
  }

  const filteredPRs = $derived.by(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = prs.filter((pr) => {
      if (hideDrafts && pr.draft) return false;
      if (filterAccountId && pr.accountId !== filterAccountId) return false;
      if (filterCI !== 'all') {
        const st = pr.ciStatus.toLowerCase();
        if (filterCI === 'failed') {
          if (st !== 'failed' && st !== 'failure' && st !== 'error') return false;
        } else if (filterCI === 'pending') {
          if (st !== 'pending' && st !== 'running' && st !== 'queued') return false;
        } else if (filterCI === 'success') {
          if (st !== 'success' && st !== 'passed') return false;
        }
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
    if (sortBy === 'title') {
      return [...list].sort((a, b) => a.title.localeCompare(b.title));
    }
    return [...list].sort((a, b) => (b.updatedAt || '').localeCompare(a.updatedAt || ''));
  });

  const indexedFilteredDiffs = $derived.by(() => {
    const q = diffFilter.trim().toLowerCase();
    const out: Array<{ df: DiffFile; key: string; counts: { adds: number; dels: number } }> = [];
    diffs.forEach((df, idx) => {
      if (!q || df.path.toLowerCase().includes(q)) {
        out.push({ df, key: diffKey(df, idx), counts: diffCounts(df) });
      }
    });
    return out;
  });

  function prMenuItems(pr: PullRequest): UiMenuItem[] {
    const items: UiMenuItem[] = [
      {
        id: 'ci-logs',
        label: 'View CI logs',
        icon: 'terminal',
        onSelect: () => void openCILogs(pr),
      },
    ];
    if (pr.webUrl) {
      items.push({
        id: 'copy-url',
        label: 'Copy URL',
        icon: 'copy',
        onSelect: () => void safeCopy(pr.webUrl, 'Copied PR URL'),
      });
    }
    if (pr.headBranch) {
      items.push({
        id: 'copy-branch',
        label: 'Copy branch',
        icon: 'git-branch',
        onSelect: () => void safeCopy(pr.headBranch, 'Copied branch'),
      });
    }
    if (items.length > 0 && pr.webUrl) {
      items.push({ id: 'sep-open', kind: 'separator' });
      items.push({
        id: 'open',
        label: 'Open in browser',
        icon: 'external',
        onSelect: () => void openInBrowser(pr),
      });
    }
    return items;
  }

  function isScopeDeniedMessage(raw: string): boolean {
    const low = raw.toLowerCase();
    return (
      low.includes('http 403') ||
      low.includes('missing required scope') ||
      low.includes('insufficient token') ||
      low.includes('insufficient_scope') ||
      low.includes('resource not accessible by personal access token')
    );
  }

  function scopeHintForProvider(prov: string): string {
    switch (prov.toLowerCase()) {
      case 'gitlab':
        return 'Rotate this account PAT with the "api" scope to approve, comment, request changes, or merge MRs.';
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

  function recordReviewError(pr: PullRequest | null, err: unknown) {
    const msg = String(err);
    okMsg = '';
    if (isScopeDeniedMessage(msg)) {
      scopeErr = {
        accountId: pr?.accountId ?? '',
        provider: pr?.provider ?? '',
        message: msg,
      };
      errMsg = '';
      onLog('reviews', 'err', msg);
      return;
    }
    scopeErr = null;
    errMsg = msg;
    onLog('reviews', 'err', msg);
  }

  function openAccountForScopeError() {
    if (ciLogsDialogOpen) closeCILogs();
    if (!scopeErr?.accountId) {
      openAccountsDialog();
      return;
    }
    const acct = accounts.find((a) => a.id === scopeErr?.accountId);
    if (acct) {
      startEditAccount(acct);
    } else {
      openAccountsDialog();
    }
  }

  function accountMenuItems(a: GitAccount): UiMenuItem[] {
    return [
      { id: 'edit', label: 'Edit / rotate PAT', icon: 'edit', onSelect: () => startEditAccount(a) },
      { id: 'sep', kind: 'separator' },
      { id: 'remove', label: 'Remove account', icon: 'trash', danger: true, onSelect: () => (removeTarget = a) },
    ];
  }

  async function safeCopy(text: string, okMsg: string) {
    const ok = await copyText(text);
    if (ok) {
      onLog('reviews', 'ok', okMsg);
    } else {
      onLog('reviews', 'warn', 'Clipboard write failed — copy manually.');
    }
  }

  function resetForm() {
    editingAcctId = '';
    provider = 'github';
    label = '';
    baseUrl = 'https://api.github.com';
    pat = '';
    formErr = '';
  }

  function openAccountsDialog() {
    formOpen = accounts.length === 0;
    accountsDialogOpen = true;
    if (accounts.length === 0) {
      queueMicrotask(() => labelInputEl?.focus());
    }
  }

  function startEditAccount(a: GitAccount) {
    editingAcctId = a.id;
    provider = a.provider || 'github';
    label = a.label;
    baseUrl = a.baseUrl;
    pat = '';
    formErr = '';
    formOpen = true;
    accountsDialogOpen = true;
    queueMicrotask(() => labelInputEl?.focus());
  }

  async function refresh(force = false) {
    loadingAccounts = true;
    errMsg = '';
    try {
      const [nextAccounts, nextProviders] = await Promise.all([
        cachedFetch('reviews:accounts', 45_000, () => reviewsApi.listGitAccounts(), force),
        cachedFetch('reviews:providers', 60_000, () => reviewsApi.registeredGitProviders(), false),
      ]);
      accounts = nextAccounts;
      if (nextProviders.length > 0) providers = nextProviders;
      if (filterAccountId && !nextAccounts.some((a) => a.id === filterAccountId)) {
        filterAccountId = '';
      }
      if (nextAccounts.length === 0) {
        prsSeq++;
        prs = [];
        closeDiff();
        formOpen = true;
      } else {
        await loadPRs(prPage);
      }
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', errMsg);
    } finally {
      loadingAccounts = false;
    }
  }

  async function loadPRs(page = 1) {
    if (accounts.length === 0) {
      prs = [];
      closeDiff();
      return;
    }
    const seq = ++prsSeq;
    const reqScope = scope;
    const targetPage = Math.max(1, page);
    prPage = targetPage;
    loadingPRs = true;
    errMsg = '';
    try {
      const batch = await reviewsApi.listPullRequestsDetailed(reqScope, targetPage);
      if (seq !== prsSeq) return;
      prs = batch.items ?? [];
      if (batch.errors && batch.errors.length > 0) {
        errMsg = batch.errors.join(' · ');
      }
    } catch (err) {
      if (seq !== prsSeq) return;
      errMsg = String(err);
    } finally {
      if (seq === prsSeq) loadingPRs = false;
    }
  }

  function isAllowedGitBaseURL(raw: string): boolean {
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

  async function saveAccount() {
    formErr = '';
    const cleanLabel = label.trim();
    const cleanURL = baseUrl.trim();
    const token = pat.trim();
    if (!cleanLabel) {
      formErr = 'Enter an account label.';
      return;
    }
    if (!editingAcctId && !token) {
      formErr = 'Enter a read-only personal access token.';
      return;
    }
    if (!isAllowedGitBaseURL(cleanURL)) {
      formErr = 'Base URL must use https:// (http:// is allowed only for 127.0.0.1, ::1, or localhost).';
      return;
    }
    try {
      await reviewsApi.saveGitAccount(
        { id: editingAcctId || '', provider, label: cleanLabel, baseUrl: cleanURL, enabled: true },
        token,
      );
      invalidateCache('reviews:accounts');
      onLog(
        'reviews',
        'ok',
        editingAcctId
          ? `updated ${provider} account "${cleanLabel}"${token ? ' (PAT rotated)' : ''}`
          : `connected ${provider} PAT via Windows Credential Manager`,
      );
      resetForm();
      formOpen = false;
      await refresh(true);
    } catch (err) {
      formErr = String(err);
    } finally {
      pat = '';
    }
  }

  async function loadCapabilities(accountId: string) {
    const seq = ++capSeq;
    try {
      const caps = await reviewsApi.getReviewCapabilities(accountId);
      if (seq !== capSeq) return;
      capabilities = caps;
    } catch {
      if (seq !== capSeq) return;
      capabilities = null;
    }
  }

  async function viewDiff(pr: PullRequest) {
    const seq = ++diffSeq;
    selectedPR = pr;
    diffs = [];
    diffFilter = '';
    expandedDiffs = {};
    fullPatchDiffs = {};
    capabilities = null;
    loadingDiff = true;
    errMsg = '';
    okMsg = '';
    scopeErr = null;
    void loadCapabilities(pr.accountId);
    try {
      const next = await reviewsApi.getPullRequestDiff(pr.accountId, pr.repo, pr.number);
      if (seq !== diffSeq) return;
      diffs = next;
    } catch (err) {
      if (seq !== diffSeq) return;
      recordReviewError(pr, err);
    } finally {
      if (seq === diffSeq) loadingDiff = false;
    }
  }

  function closeDiff() {
    diffSeq++;
    capSeq++;
    selectedPR = null;
    diffs = [];
    capabilities = null;
    diffFilter = '';
    expandedDiffs = {};
    fullPatchDiffs = {};
    loadingDiff = false;
  }

  async function submitApprove() {
    const pr = selectedPR;
    if (!pr || actionBusy) return;
    actionBusy = 'approve';
    errMsg = '';
    okMsg = '';
    scopeErr = null;
    try {
      await reviewsApi.approvePR(pr.accountId, pr.repo, pr.number, approveBody.trim());
      approveDialogOpen = false;
      approveBody = '';
      const sep = pr.provider === 'gitlab' ? '!' : '#';
      okMsg = `Approved ${pr.repo}${sep}${pr.number}.`;
      onLog('reviews', 'ok', okMsg);
      await loadPRs(prPage);
    } catch (err) {
      approveDialogOpen = false;
      recordReviewError(pr, err);
    } finally {
      actionBusy = '';
    }
  }

  async function submitRequestChanges() {
    const pr = selectedPR;
    if (!pr || actionBusy) return;
    const body = requestChangesBody.trim();
    if (!body) {
      requestChangesErr = 'Enter a comment describing the requested changes.';
      return;
    }
    requestChangesErr = '';
    actionBusy = 'request_changes';
    errMsg = '';
    okMsg = '';
    scopeErr = null;
    try {
      await reviewsApi.requestChangesPR(pr.accountId, pr.repo, pr.number, body);
      requestChangesDialogOpen = false;
      requestChangesBody = '';
      okMsg =
        pr.provider === 'gitlab'
          ? `Posted change-request note on ${pr.repo}!${pr.number}.`
          : `Requested changes on ${pr.repo}#${pr.number}.`;
      onLog('reviews', 'ok', okMsg);
      await loadPRs(prPage);
    } catch (err) {
      requestChangesDialogOpen = false;
      recordReviewError(pr, err);
    } finally {
      actionBusy = '';
    }
  }

  async function submitComment() {
    const pr = selectedPR;
    if (!pr || actionBusy) return;
    const body = commentBody.trim();
    if (!body) {
      commentErr = 'Enter a comment message.';
      return;
    }
    commentErr = '';
    actionBusy = 'comment';
    errMsg = '';
    okMsg = '';
    scopeErr = null;
    try {
      await reviewsApi.postPRComment(pr.accountId, pr.repo, pr.number, body);
      commentDialogOpen = false;
      commentBody = '';
      const sep = pr.provider === 'gitlab' ? '!' : '#';
      okMsg = `Posted comment on ${pr.repo}${sep}${pr.number}.`;
      onLog('reviews', 'ok', okMsg);
    } catch (err) {
      commentDialogOpen = false;
      recordReviewError(pr, err);
    } finally {
      actionBusy = '';
    }
  }

  async function submitMerge() {
    const pr = selectedPR;
    if (!pr || actionBusy) return;
    actionBusy = 'merge';
    errMsg = '';
    okMsg = '';
    scopeErr = null;
    try {
      await reviewsApi.mergePR(pr.accountId, pr.repo, pr.number, mergeMethod);
      mergeDialogOpen = false;
      const sep = pr.provider === 'gitlab' ? '!' : '#';
      okMsg = `Merged ${pr.repo}${sep}${pr.number} (${mergeMethod}).`;
      onLog('reviews', 'ok', okMsg);
      closeDiff();
      await loadPRs(prPage);
    } catch (err) {
      mergeDialogOpen = false;
      recordReviewError(pr, err);
    } finally {
      actionBusy = '';
    }
  }

  async function openCILogs(pr: PullRequest) {
    ciLogsTarget = pr;
    ciLogsDialogOpen = true;
    await fetchCILogs(pr);
  }

  async function fetchCILogs(pr: PullRequest) {
    const seq = ++ciLogsSeq;
    ciLogsLoading = true;
    ciLogsErr = '';
    ciLogsText = '';
    try {
      const text = await reviewsApi.getPRChecksLogs(pr.accountId, pr.repo, pr.number);
      if (seq !== ciLogsSeq) return;
      ciLogsText = text;
    } catch (err) {
      if (seq !== ciLogsSeq) return;
      const msg = String(err);
      ciLogsErr = msg;
      if (isScopeDeniedMessage(msg)) {
        scopeErr = { accountId: pr.accountId, provider: pr.provider, message: msg };
      }
      onLog('reviews', 'err', msg);
    } finally {
      if (seq === ciLogsSeq) ciLogsLoading = false;
    }
  }

  function closeCILogs() {
    ciLogsSeq++;
    ciLogsDialogOpen = false;
    ciLogsLoading = false;
  }

  function setAllDiffs(expanded: boolean) {
    const next: Record<string, boolean> = {};
    for (const item of indexedFilteredDiffs) {
      next[item.key] = expanded;
    }
    expandedDiffs = next;
  }

  async function performCheckout(pr: PullRequest, match: Site) {
    checkingOutId = pr.id;
    errMsg = '';
    try {
      await reviewsApi.checkoutBranch(match.path, pr.headBranch);
      onLog('reviews', 'ok', `checked out ${pr.headBranch} in ${match.domain}`);
      onSitesChanged?.();
    } catch (err) {
      errMsg = `Checkout failed for ${match.domain}: ${String(err)}`;
      onLog('reviews', 'err', errMsg);
    } finally {
      checkingOutId = '';
    }
  }

  function requestCheckout(pr: PullRequest) {
    const match = matchedSiteByPR.get(pr.id) ?? null;
    if (!match) {
      errMsg = `No local site matched remote ${pr.repo}.`;
      onLog('reviews', 'warn', errMsg);
      return;
    }
    if (match.git.dirty > 0) {
      dirtyCheckoutTarget = { pr, site: match };
      return;
    }
    void performCheckout(pr, match);
  }

  async function openInBrowser(pr: PullRequest) {
    if (!pr.webUrl) return;
    try {
      await coreApi.openURL(pr.webUrl);
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', errMsg);
    }
  }

  async function confirmRemoveAccount() {
    const tgt = removeTarget;
    removeTarget = null;
    if (!tgt) return;
    try {
      await reviewsApi.deleteGitAccount(tgt.id);
      invalidateCache('reviews:accounts');
      if (editingAcctId === tgt.id) resetForm();
      prs = prs.filter((p) => p.accountId !== tgt.id);
      if (selectedPR?.accountId === tgt.id) closeDiff();
      onLog('reviews', 'ok', `removed ${tgt.label}`);
      await refresh(true);
    } catch (err) {
      errMsg = String(err);
      onLog('reviews', 'err', String(err));
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (
      e.key === 'Escape' &&
      selectedPR &&
      !removeTarget &&
      !dirtyCheckoutTarget &&
      !accountsDialogOpen &&
      !anyActionDialogOpen
    ) {
      closeDiff();
    }
  }

  function clearFilters() {
    searchQuery = '';
    filterAccountId = '';
    filterCI = 'all';
    hideDrafts = false;
  }

  onMount(() => {
    void refresh(false);
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} />

{#snippet prListPane()}
  <section class="wb-pane flex-1" aria-label="Pull requests inbox">
    {#if prs.length > 0 || prPage > 1}
      <div class="filter-bar">
        <div class="search-wrap flex-1">
          <span class="search-icon" aria-hidden="true">
            <Icon name="search" size={13} />
          </span>
          <input
            class="ui-input search-in w-full"
            type="text"
            aria-label="Search pull requests"
            placeholder="Search title, repo, author, branch…"
            bind:value={searchQuery}
          />
        </div>
        {#if accounts.length > 1}
          <UiSelect
            compact
            ariaLabel="Filter by account"
            items={accountSelectItems}
            value={filterAccountId || ALL_ACCOUNTS}
            onValueChange={(v) => (filterAccountId = v === ALL_ACCOUNTS ? '' : v)}
          />
        {/if}
        <UiSelect
          compact
          ariaLabel="Filter by CI status"
          items={ciSelectItems}
          value={filterCI}
          onValueChange={(v) => (filterCI = v as typeof filterCI)}
        />
        <UiSelect
          compact
          ariaLabel="Sort pull requests"
          items={sortSelectItems}
          value={sortBy}
          onValueChange={(v) => (sortBy = v as typeof sortBy)}
        />
        <label class="draft-toggle">
          <input type="checkbox" bind:checked={hideDrafts} />
          <span>Hide drafts</span>
        </label>
        <div class="pager row-gap-sm">
          <UiButton
            size="sm"
            variant="ghost"
            disabled={loadingPRs || prPage <= 1}
            onclick={() => void loadPRs(prPage - 1)}
          >
            Prev
          </UiButton>
          <span class="pager-label">p.{prPage}</span>
          <UiButton
            size="sm"
            variant="ghost"
            disabled={loadingPRs || prs.length === 0}
            onclick={() => void loadPRs(prPage + 1)}
          >
            Next
          </UiButton>
        </div>
      </div>
    {/if}

    <div class="wb-sidebar-list">
      {#if loadingPRs && prs.length === 0}
        <div class="skel-wrap">
          <div class="skel pr-skel"></div>
          <div class="skel pr-skel"></div>
          <div class="skel pr-skel"></div>
        </div>
      {:else if prs.length === 0}
        <UiEmptyState
          centered
          icon="reviews"
          title={accounts.length === 0 ? 'No accounts connected' : 'No open pull requests'}
          description={accounts.length === 0
            ? 'Connect a GitHub, GitLab, Bitbucket, Gitea, Forgejo, or Azure DevOps token to load open pull and merge requests.'
            : 'Nothing open for this scope right now.'}
        >
          {#snippet action()}
            {#if accounts.length === 0}
              <UiButton variant="primary" size="sm" icon="key" onclick={openAccountsDialog}>Add account</UiButton>
            {:else}
              <UiButton size="sm" icon="refresh" disabled={loadingPRs} onclick={() => void refresh(true)}>
                Refresh
              </UiButton>
            {/if}
          {/snippet}
        </UiEmptyState>
      {:else if filteredPRs.length === 0}
        <UiEmptyState
          centered
          icon="filter"
          title="No matching pull requests"
          description="Adjust or clear your active filters."
        >
          {#snippet action()}
            <UiButton size="sm" onclick={clearFilters}>Clear filters</UiButton>
          {/snippet}
        </UiEmptyState>
      {:else}
        {#each filteredPRs as pr (pr.id)}
          {@const matchedSite = matchedSiteByPR.get(pr.id) ?? null}
          {@const menuItems = prMenuItems(pr)}
          <div class="list-row pr-row" class:sel-row={selectedPR?.id === pr.id}>
            <div class="list-row-main">
              <div class="pr-title-line">
                <span class="pr-title truncate">{pr.title}</span>
                {#if pr.draft}
                  <span class="pr-flag">Draft</span>
                {/if}
                {#if matchedSite}
                  <span
                    class="site-match"
                    title={matchedSite.git.dirty > 0
                      ? `${matchedSite.path} (${matchedSite.git.dirty} dirty)`
                      : matchedSite.path}
                  >
                    <UiStatusDot tone={matchedSite.git.dirty > 0 ? 'warn' : 'ok'} label={matchedSite.domain} mono />
                  </span>
                {/if}
              </div>
              <div class="list-row-sub pr-meta">
                <span class="mono">{pr.repo}#{pr.number}</span>
                <span class="meta-dot">·</span>
                <span>{pr.author}</span>
                {#if pr.headBranch}
                  <span class="meta-dot">·</span>
                  <span class="mono truncate">{pr.headBranch}{pr.baseBranch ? ` → ${pr.baseBranch}` : ''}</span>
                {/if}
                {#if pr.updatedAt}
                  <span class="meta-dot">·</span>
                  <span>{formatRelativeTime(pr.updatedAt)}</span>
                {/if}
              </div>
            </div>
            <div class="pr-actions">
              <UiStatusDot tone={ciDotTone(pr.ciStatus)} label={pr.ciStatus || 'unknown'} />
              <div class="row-hover-actions">
                {#if pr.webUrl}
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="external"
                    ariaLabel="Open {pr.repo}#{pr.number} in browser"
                    title="Open in browser"
                    onclick={() => void openInBrowser(pr)}
                  />
                {/if}
                {#if pr.headBranch}
                  <UiButton
                    size="sm"
                    variant="ghost"
                    icon="git-branch"
                    disabled={!matchedSite || checkingOutId === pr.id}
                    title={matchedSite
                      ? `Checkout ${pr.headBranch} in ${matchedSite.domain}`
                      : `No local site matches ${pr.repo}`}
                    onclick={() => requestCheckout(pr)}
                  >
                    {checkingOutId === pr.id ? 'Checking out…' : 'Checkout'}
                  </UiButton>
                {/if}
                {#if menuItems.length > 0}
                  <UiDropdownMenu
                    align="end"
                    triggerClass="btn-icon sm"
                    triggerIcon="more-horizontal"
                    triggerIconSize={14}
                    ariaLabel="More actions for {pr.repo}#{pr.number}"
                    items={menuItems}
                  />
                {/if}
              </div>
              <UiButton size="sm" onclick={() => void viewDiff(pr)}>Diff</UiButton>
            </div>
          </div>
        {/each}
      {/if}
    </div>
  </section>
{/snippet}

{#snippet diffPane()}
  {#if selectedPR}
    <section class="wb-pane flex-1" aria-label="Pull request diff">
      <div class="wb-pane-head diff-head">
        <div class="row-gap min-w-0">
          <span>Diff</span>
          <span class="mono truncate diff-repo">{selectedPR.repo}#{selectedPR.number}</span>
          <span class="diff-count">
            {indexedFilteredDiffs.length}{indexedFilteredDiffs.length !== diffs.length ? ` / ${diffs.length}` : ''} files
          </span>
        </div>
        <div class="row-gap-sm">
          {#if diffs.length > 0}
            <input
              class="ui-input diff-filter"
              type="text"
              aria-label="Filter diff files"
              placeholder="Filter files…"
              bind:value={diffFilter}
            />
            <UiButton size="sm" variant="ghost" onclick={() => setAllDiffs(true)}>Expand all</UiButton>
            <UiButton size="sm" variant="ghost" onclick={() => setAllDiffs(false)}>Collapse all</UiButton>
          {/if}
          <UiButton
            variant="icon"
            size="sm"
            icon="close"
            ariaLabel="Close diff"
            title="Close (Esc)"
            onclick={closeDiff}
          />
        </div>
      </div>
      <div class="review-action-bar" aria-label="Review actions">
        <UiButton
          size="sm"
          icon="check-circle"
          disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canApprove)}
          loading={actionBusy === 'approve'}
          onclick={() => {
            approveBody = '';
            approveDialogOpen = true;
          }}
        >
          Approve
        </UiButton>
        <UiButton
          size="sm"
          icon="alert-triangle"
          disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canRequestChanges)}
          loading={actionBusy === 'request_changes'}
          onclick={() => {
            requestChangesBody = '';
            requestChangesErr = '';
            requestChangesDialogOpen = true;
          }}
        >
          Request changes
        </UiButton>
        <UiButton
          size="sm"
          icon="send"
          disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canComment)}
          loading={actionBusy === 'comment'}
          onclick={() => {
            commentBody = '';
            commentErr = '';
            commentDialogOpen = true;
          }}
        >
          Comment
        </UiButton>
        <UiButton
          size="sm"
          variant="primary"
          icon="git-branch"
          disabled={Boolean(actionBusy) || (capabilities !== null && !capabilities.canMerge)}
          loading={actionBusy === 'merge'}
          onclick={() => {
            mergeMethod = 'merge';
            mergeDialogOpen = true;
          }}
        >
          Merge
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          icon="terminal"
          disabled={capabilities !== null && !capabilities.canViewCILogs}
          onclick={() => selectedPR && void openCILogs(selectedPR)}
        >
          CI logs
        </UiButton>
        {#if capabilities?.notes}
          <span class="cap-note truncate" title={capabilities.notes}>{capabilities.notes}</span>
        {/if}
      </div>
      <div class="diff-list">
        {#if loadingDiff}
          <div class="skel-wrap">
            <div class="skel row-skel"></div>
            <div class="skel row-skel"></div>
          </div>
        {:else if diffs.length === 0}
          <div class="diff-note">No file diffs returned.</div>
        {:else if indexedFilteredDiffs.length === 0}
          <div class="diff-note">No files match "{diffFilter}".</div>
        {:else}
          {#each indexedFilteredDiffs as { df, key, counts } (key)}
            {@const isExpanded = Boolean(expandedDiffs[key])}
            {@const patchText = df.patch || ''}
            {@const showFull = Boolean(fullPatchDiffs[key])}
            {@const isTrunc = patchText.length > PATCH_PREVIEW_LIMIT && !showFull}
            <div class="diff-file">
              <div class="file-head">
                <button
                  class="file-name"
                  type="button"
                  aria-expanded={isExpanded}
                  onclick={() => {
                    expandedDiffs = { ...expandedDiffs, [key]: !isExpanded };
                  }}
                >
                  <span class="mono file-path" title={df.path}>{df.path}</span>
                  <span class="file-counts mono">
                    <span class="add-cnt">+{counts.adds}</span>
                    <span class="del-cnt">-{counts.dels}</span>
                    <span class="muted toggle-word">{isExpanded ? 'Hide' : 'Show'}</span>
                  </span>
                </button>
                <div class="row-gap-sm file-actions">
                  <UiButton
                    variant="icon"
                    size="sm"
                    icon="copy"
                    ariaLabel="Copy file path"
                    title="Copy path"
                    onclick={() => void safeCopy(df.path, 'Copied file path')}
                  />
                  {#if patchText}
                    <UiButton size="sm" variant="ghost" onclick={() => void safeCopy(patchText, 'Copied file patch')}>
                      Copy patch
                    </UiButton>
                  {/if}
                </div>
              </div>
              {#if isExpanded}
                {#if !patchText}
                  <div class="diff-binary">(binary or empty diff)</div>
                {:else}
                  {@const displayedPatch = isTrunc ? patchText.slice(0, PATCH_PREVIEW_LIMIT) : patchText}
                  <div class="patch-wrap">
                    <UiCodeEditor
                      value={displayedPatch}
                      lang="diff"
                      readOnly
                      lineNumbers={false}
                      maxHeight="480px"
                      ariaLabel={`Patch for ${df.path}`}
                    />
                    {#if isTrunc}
                      <div class="diff-trunc-note mono">
                        … (truncated at 32 KiB of {patchText.length} chars)
                      </div>
                    {/if}
                  </div>
                  {#if patchText.length > PATCH_PREVIEW_LIMIT}
                    <div class="patch-actions">
                      <UiButton
                        size="sm"
                        onclick={() => {
                          fullPatchDiffs = { ...fullPatchDiffs, [key]: !fullPatchDiffs[key] };
                        }}
                      >
                        {fullPatchDiffs[key]
                          ? 'Show 32 KiB preview'
                          : `Show full patch (${Math.ceil(patchText.length / 1024)} KiB)`}
                      </UiButton>
                    </div>
                  {/if}
                {/if}
              {/if}
            </div>
          {/each}
        {/if}
      </div>
    </section>
  {/if}
{/snippet}

<div class="workbench">
  <UiToolbar title="Reviews">
    {#snippet meta()}
      {#if accounts.length > 0}
        <span>{filteredPRs.length}{prs.length !== filteredPRs.length ? ` / ${prs.length}` : ''} open</span>
      {:else}
        <span>No accounts</span>
      {/if}
    {/snippet}
    {#snippet actions()}
      <UiTabs
        variant="segmented"
        size="sm"
        ariaLabel="Pull request scope"
        items={scopeTabItems}
        value={scope}
        onValueChange={(next) => {
          scope = next as 'authored' | 'review';
          void loadPRs();
        }}
      />
      <UiButton size="sm" icon="key" onclick={openAccountsDialog}>
        Accounts{accounts.length > 0 ? ` (${accounts.length})` : ''}
      </UiButton>
      <UiButton
        variant="icon"
        size="sm"
        icon="refresh"
        loading={loadingAccounts || loadingPRs}
        disabled={loadingAccounts || loadingPRs}
        ariaLabel="Refresh pull requests"
        title="Refresh"
        onclick={() => void refresh(true)}
      />
      <UiDropdownMenu
        align="end"
        triggerClass="btn-icon sm"
        triggerIcon="more-horizontal"
        triggerIconSize={14}
        ariaLabel="More reviews actions"
        items={toolbarMenuItems}
      />
    {/snippet}
  </UiToolbar>

  {#if scopeErr}
    <div class="inline-banner err scope-banner" role="alert">
      <div class="scope-banner-body">
        <span class="scope-banner-title">Token scope insufficient (HTTP 403)</span>
        <span class="scope-banner-msg">{scopeErr.message}</span>
        <span class="scope-banner-hint">{scopeHintForProvider(scopeErr.provider)}</span>
      </div>
      <div class="row-gap-sm scope-banner-actions">
        <UiButton size="sm" icon="key" onclick={openAccountForScopeError}>Update PAT</UiButton>
        <UiButton size="sm" variant="ghost" onclick={() => (scopeErr = null)}>Dismiss</UiButton>
      </div>
    </div>
  {/if}

  {#if okMsg}
    <div class="inline-banner ok" role="status">
      <span class="truncate">{okMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => (okMsg = '')}>Dismiss</UiButton>
    </div>
  {/if}

  {#if errMsg}
    <div class="inline-banner err" role="alert">
      <span class="truncate">{errMsg}</span>
      <UiButton size="sm" variant="ghost" onclick={() => (errMsg = '')}>Dismiss</UiButton>
    </div>
  {/if}

  <div class="wb-body">
    {#if selectedPR}
      <UiSplitPane
        direction="vertical"
        storageKey="reviews-diff-split"
        defaultSize={280}
        minFirst={140}
        minSecond={180}
        ariaLabel="Resize pull requests and diff"
        first={prListPane}
        second={diffPane}
      />
    {:else}
      {@render prListPane()}
    {/if}
  </div>
</div>

<UiDialog
  open={accountsDialogOpen}
  onClose={() => {
    accountsDialogOpen = false;
    formErr = '';
  }}
  title="Accounts"
  description="Personal access tokens stored strictly in Windows Credential Manager."
  width="560px"
>
  <div class="stack">
    <div class="row-between">
      <span class="acct-count">{accounts.length} connected</span>
      {#if accounts.length > 0}
        <UiButton
          size="sm"
          icon={formOpen ? 'close' : 'plus'}
          onclick={() => {
            if (formOpen && editingAcctId) resetForm();
            formOpen = !formOpen;
          }}
        >
          {formOpen ? 'Hide form' : 'Add account'}
        </UiButton>
      {/if}
    </div>

    {#if loadingAccounts && accounts.length === 0}
      <div class="stack-sm">
        <div class="skel row-skel"></div>
        <div class="skel row-skel"></div>
      </div>
    {:else if accounts.length > 0}
      <div class="acct-list">
        {#each accounts as a (a.id)}
          <div class="list-row">
            <div class="list-row-main">
              <span class="list-row-title">{a.label}</span>
              <span class="list-row-sub mono">{a.provider} · {a.baseUrl}</span>
            </div>
            <div class="row-gap-sm">
              <UiButton size="sm" variant="ghost" onclick={() => startEditAccount(a)}>Edit</UiButton>
              <UiDropdownMenu
                align="end"
                triggerClass="btn-icon sm"
                triggerIcon="more-horizontal"
                triggerIconSize={14}
                ariaLabel="Actions for {a.label}"
                items={accountMenuItems(a)}
              />
            </div>
          </div>
        {/each}
      </div>
    {/if}

    {#if formOpen || accounts.length === 0}
      <form
        class="stack"
        class:form-divider={accounts.length > 0}
        onsubmit={(e) => {
          e.preventDefault();
          void saveAccount();
        }}
      >
        <div class="row-between">
          <span class="form-title">{editingAcctId ? 'Edit account / rotate PAT' : 'Connect PAT account'}</span>
          {#if editingAcctId}
            <UiButton size="sm" variant="ghost" onclick={resetForm}>Cancel edit</UiButton>
          {/if}
        </div>
        <div class="form-grid-2">
          <UiFormField label="Provider">
            <UiSelect
              fullWidth
              ariaLabel="Git provider"
              items={providerSelectItems}
              value={provider}
              onValueChange={(next) => {
                provider = next;
                if (!editingAcctId) {
                  baseUrl = defaultBaseUrlForProvider(provider);
                }
              }}
            />
          </UiFormField>
          <UiFormField label="Account label" forId="reviews-acct-label">
            <input
              id="reviews-acct-label"
              class="ui-input w-full"
              bind:this={labelInputEl}
              placeholder="Work GitLab"
              bind:value={label}
            />
          </UiFormField>
        </div>
        <UiFormField label="Base URL" forId="reviews-acct-url">
          <input
            id="reviews-acct-url"
            class="ui-input mono w-full"
            placeholder={baseUrlPlaceholderForProvider(provider)}
            bind:value={baseUrl}
          />
        </UiFormField>
        <UiFormField
          label="Personal access token"
          forId="reviews-acct-pat"
          hint={scopeHintForProvider(provider)}
          error={formErr || undefined}
        >
          <div class="row-gap-sm">
            <input
              id="reviews-acct-pat"
              class="ui-input mono flex-1"
              type={showPAT ? 'text' : 'password'}
              autocomplete="new-password"
              placeholder={editingAcctId ? 'Leave blank to keep current PAT' : patPlaceholderForProvider(provider)}
              bind:value={pat}
            />
            <UiButton size="sm" onclick={() => (showPAT = !showPAT)}>
              {showPAT ? 'Hide' : 'Show'}
            </UiButton>
          </div>
        </UiFormField>
        <div class="form-actions">
          <UiButton type="submit" variant="primary">
            {editingAcctId ? 'Save account' : 'Add account'}
          </UiButton>
        </div>
      </form>
    {/if}
  </div>
</UiDialog>

<ConfirmModal
  open={removeTarget !== null}
  title={`Remove "${removeTarget?.label ?? ''}"?`}
  message="This removes the account reference and deletes its stored PAT from Windows Credential Manager."
  confirmLabel="Remove account"
  danger={true}
  onCancel={() => (removeTarget = null)}
  onConfirm={confirmRemoveAccount}
/>

<ConfirmModal
  open={dirtyCheckoutTarget !== null}
  title={`Uncommitted changes in ${dirtyCheckoutTarget?.site.domain ?? ''}`}
  message={`"${dirtyCheckoutTarget?.site.domain ?? ''}" has ${dirtyCheckoutTarget?.site.git.dirty ?? 0} uncommitted change(s). Still fetch and checkout "${dirtyCheckoutTarget?.pr.headBranch ?? ''}"?`}
  confirmLabel="Checkout anyway"
  danger={true}
  onCancel={() => (dirtyCheckoutTarget = null)}
  onConfirm={() => {
    const tgt = dirtyCheckoutTarget;
    dirtyCheckoutTarget = null;
    if (tgt) void performCheckout(tgt.pr, tgt.site);
  }}
/>

<UiAlertDialog
  open={approveDialogOpen}
  title={`Approve ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}?`}
  description="Submit an approval review for this pull/merge request."
  dismissible={actionBusy !== 'approve'}
  onClose={() => (approveDialogOpen = false)}
>
  {#snippet body()}
    <UiFormField label="Optional comment" forId="reviews-approve-body">
      <textarea
        id="reviews-approve-body"
        class="ui-textarea w-full"
        rows="3"
        placeholder="Looks good to me"
        bind:value={approveBody}></textarea>
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={actionBusy === 'approve'} onclick={() => (approveDialogOpen = false)}>
      Cancel
    </UiButton>
    <UiButton size="sm" variant="primary" loading={actionBusy === 'approve'} onclick={() => void submitApprove()}>
      Approve
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiAlertDialog
  open={requestChangesDialogOpen}
  title={`Request changes on ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}`}
  description={selectedPR?.provider === 'gitlab'
    ? 'GitLab CE lacks a formal request-changes state. This posts a clearly prefixed MR note.'
    : 'Submit a formal Request Changes review. A comment is required.'}
  dismissible={actionBusy !== 'request_changes'}
  onClose={() => (requestChangesDialogOpen = false)}
>
  {#snippet body()}
    <UiFormField label="Requested changes" forId="reviews-req-changes-body" error={requestChangesErr || undefined}>
      <textarea
        id="reviews-req-changes-body"
        class="ui-textarea w-full"
        rows="4"
        placeholder="Describe what needs to be changed before approval…"
        bind:value={requestChangesBody}></textarea>
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton
      size="sm"
      variant="ghost"
      disabled={actionBusy === 'request_changes'}
      onclick={() => (requestChangesDialogOpen = false)}
    >
      Cancel
    </UiButton>
    <UiButton
      size="sm"
      variant="danger"
      loading={actionBusy === 'request_changes'}
      onclick={() => void submitRequestChanges()}
    >
      Request changes
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiDialog
  open={commentDialogOpen}
  title={`Comment on ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}`}
  description="Post a conversation comment on this pull/merge request."
  width="520px"
  dismissible={actionBusy !== 'comment'}
  onClose={() => (commentDialogOpen = false)}
>
  <form
    class="stack"
    onsubmit={(e) => {
      e.preventDefault();
      void submitComment();
    }}
  >
    <UiFormField label="Comment" forId="reviews-comment-body" error={commentErr || undefined}>
      <textarea
        id="reviews-comment-body"
        class="ui-textarea w-full"
        rows="5"
        placeholder="Write your review comment…"
        bind:value={commentBody}></textarea>
    </UiFormField>
    <div class="form-actions">
      <UiButton
        size="sm"
        variant="ghost"
        disabled={actionBusy === 'comment'}
        onclick={() => (commentDialogOpen = false)}
      >
        Cancel
      </UiButton>
      <UiButton type="submit" size="sm" variant="primary" loading={actionBusy === 'comment'}>Post comment</UiButton>
    </div>
  </form>
</UiDialog>

<UiAlertDialog
  open={mergeDialogOpen}
  title={`Merge ${selectedPR?.repo ?? ''}#${selectedPR?.number ?? ''}?`}
  description="This action merges the branch on the remote repository and cannot be undone from dev0."
  dismissible={actionBusy !== 'merge'}
  onClose={() => (mergeDialogOpen = false)}
>
  {#snippet body()}
    <UiFormField label="Merge strategy">
      <UiSelect
        fullWidth
        ariaLabel="Merge strategy"
        items={mergeMethodItems}
        value={mergeMethod}
        onValueChange={(v) => (mergeMethod = v as 'merge' | 'squash' | 'rebase')}
      />
    </UiFormField>
  {/snippet}
  {#snippet actions()}
    <UiButton size="sm" variant="ghost" disabled={actionBusy === 'merge'} onclick={() => (mergeDialogOpen = false)}>
      Cancel
    </UiButton>
    <UiButton size="sm" variant="primary" loading={actionBusy === 'merge'} onclick={() => void submitMerge()}>
      Confirm merge
    </UiButton>
  {/snippet}
</UiAlertDialog>

<UiDialog
  open={ciLogsDialogOpen}
  title={`CI logs · ${ciLogsTarget?.repo ?? ''}#${ciLogsTarget?.number ?? ''}`}
  description="Bounded preview (up to 1 MiB) of check runs and pipeline job logs."
  width="860px"
  onClose={closeCILogs}
>
  <div class="stack">
    <div class="row-between">
      <span class="acct-count mono">{ciLogsTarget?.headBranch || 'HEAD'}</span>
      <div class="row-gap-sm">
        <UiButton
          size="sm"
          icon="refresh"
          loading={ciLogsLoading}
          disabled={ciLogsLoading || !ciLogsTarget}
          onclick={() => ciLogsTarget && void fetchCILogs(ciLogsTarget)}
        >
          Refresh
        </UiButton>
        <UiButton
          size="sm"
          variant="ghost"
          icon="copy"
          disabled={!ciLogsText}
          onclick={() => void safeCopy(ciLogsText, 'Copied CI logs')}
        >
          Copy logs
        </UiButton>
      </div>
    </div>

    {#if ciLogsErr}
      <div class="inline-banner err" role="alert">
        <span class="ci-err-text">{ciLogsErr}</span>
        {#if isScopeDeniedMessage(ciLogsErr)}
          <UiButton size="sm" icon="key" onclick={openAccountForScopeError}>Update PAT</UiButton>
        {/if}
      </div>
    {/if}

    {#if ciLogsLoading}
      <div class="stack-sm">
        <div class="skel row-skel"></div>
        <div class="skel pr-skel"></div>
      </div>
    {:else if ciLogsText}
      <div class="ci-logs-wrap">
        <UiCodeEditor
          value={ciLogsText}
          lang="text"
          readOnly
          lineNumbers={false}
          maxHeight="460px"
          ariaLabel="CI logs output"
        />
      </div>
    {/if}
  </div>
</UiDialog>

<style>
  .filter-bar {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .search-wrap {
    position: relative;
    display: flex;
    align-items: center;
    min-width: 180px;
  }
  .search-icon {
    position: absolute;
    left: 9px;
    color: var(--muted);
    display: inline-flex;
    pointer-events: none;
  }
  .search-in {
    height: var(--input-h-sm);
    padding-left: 28px;
    font-size: 0.8571rem;
  }
  .draft-toggle {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 0.8571rem;
    color: var(--text-2);
    white-space: nowrap;
    cursor: pointer;
  }
  .pager {
    margin-left: auto;
  }
  .pager-label {
    font-size: 0.8571rem;
    color: var(--muted);
    min-width: 24px;
    text-align: center;
  }
  .pr-row {
    padding: var(--list-row-pad);
    gap: 12px;
  }
  .pr-title-line {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .pr-title {
    font-weight: 600;
    color: var(--text);
    min-width: 0;
  }
  .pr-flag {
    font-size: 0.7857rem;
    font-weight: 600;
    color: var(--muted);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-xs);
    padding: 0 5px;
    flex: none;
  }
  .site-match {
    display: inline-flex;
    flex: none;
  }
  .pr-meta {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
  }
  .meta-dot {
    color: var(--border-strong);
    flex: none;
  }
  .pr-actions {
    display: flex;
    align-items: center;
    gap: 10px;
    flex: none;
  }
  .skel-wrap {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding: 12px 14px;
  }
  .row-skel {
    height: 40px;
    width: 100%;
  }
  .pr-skel {
    height: 52px;
    width: 100%;
  }
  .acct-count {
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .acct-list {
    border-top: 1px solid var(--border);
  }
  .form-divider {
    padding-top: 12px;
    border-top: 1px solid var(--border);
  }
  .form-title {
    font-size: 0.8571rem;
    font-weight: 600;
    color: var(--text-2);
  }
  .diff-head {
    flex-wrap: nowrap;
  }
  .diff-repo {
    color: var(--text-2);
    font-weight: 500;
  }
  .diff-count {
    font-size: 0.8571rem;
    font-weight: 400;
    color: var(--muted);
    flex: none;
  }
  .diff-filter {
    height: var(--input-h-sm);
    width: 160px;
    font-size: 0.8571rem;
  }
  .diff-list {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .diff-note {
    padding: 16px 14px;
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .diff-binary {
    padding: 12px 14px;
    background: var(--bg-deep);
    font-size: 0.8571rem;
    color: var(--muted);
  }
  .diff-file {
    border-bottom: 1px solid var(--border);
  }
  .file-head {
    display: flex;
    align-items: center;
    gap: 8px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    padding-right: 10px;
  }
  .file-name {
    flex: 1;
    min-width: 0;
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    padding: 7px 14px;
    font-weight: 600;
    text-align: left;
    color: var(--text);
  }
  .file-path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    min-width: 0;
  }
  .file-counts {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 0.8571rem;
    font-weight: 500;
    flex: none;
    white-space: nowrap;
  }
  .toggle-word {
    font-family: var(--font-ui);
    font-weight: 400;
  }
  .add-cnt {
    color: var(--teal);
  }
  .del-cnt {
    color: var(--red);
  }
  .file-actions {
    flex: none;
  }
  .patch-wrap {
    background: var(--bg-deep);
  }
  .diff-trunc-note {
    padding: 4px 12px;
    background: var(--surface);
    color: var(--accent);
    font-size: 0.7857rem;
    border-top: 1px solid var(--border);
  }
  .patch-actions {
    padding: 8px 14px;
    background: var(--bg-ctx);
    border-top: 1px solid var(--border);
  }
  .review-action-bar {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 7px 14px;
    background: var(--bg-ctx);
    border-bottom: 1px solid var(--border);
    flex-wrap: wrap;
    flex: none;
  }
  .cap-note {
    margin-left: auto;
    font-size: 0.7857rem;
    color: var(--muted);
    max-width: 340px;
  }
  .scope-banner {
    align-items: flex-start;
    gap: 12px;
  }
  .scope-banner-body {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .scope-banner-title {
    font-weight: 600;
    font-size: 0.8571rem;
  }
  .scope-banner-msg {
    font-family: var(--font-mono);
    font-size: 0.7857rem;
    overflow-wrap: anywhere;
  }
  .scope-banner-hint {
    font-size: 0.7857rem;
    color: var(--text-2);
  }
  .scope-banner-actions {
    flex: none;
  }
  .ci-err-text {
    font-size: 0.8571rem;
    overflow-wrap: anywhere;
  }
  .ci-logs-wrap {
    border: 1px solid var(--border);
    border-radius: var(--radius-md);
    overflow: hidden;
    background: var(--bg-deep);
  }
</style>
