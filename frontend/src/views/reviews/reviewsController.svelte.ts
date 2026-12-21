import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { copyText } from '../../lib/ui';
import { reviewsApi, type ReviewCapabilities } from '../../modules/reviews/api';
import type { DiffFile, GitAccount, PullRequest, PullRequestThread, Site } from '../../lib/types';
import {
  diffCounts,
  diffKey,
  filterAndSortPRs,
  isScopeDeniedMessage,
  normalizeRepoSlug,
  parseAccountFetchErrors,
  type AccountFetchError,
  type DirtyCheckoutTarget,
  type IndexedDiffItem,
  type MergeMethod,
  type ReviewFilterCI,
  type ReviewScope,
  type ReviewSortBy,
  type ScopeErrorState,
  type WorktreeCleanupTarget,
} from './reviewsHelpers';

export interface ReviewsControllerOptions {
  getSites: () => Site[];
  onLog: (source: string, level: string, message: string) => void;
  onSitesChanged?: () => void;
  prepareAccountsOpen: (forceOpenForm?: boolean) => void;
  startEditAccount: (acct: GitAccount) => void;
  getEditingAcctId: () => string;
  resetAccountsForm: () => void;
}

export class ReviewsController {
  private readonly opts: ReviewsControllerOptions;
  private prsSeq = 0;
  private diffSeq = 0;
  private threadSeq = 0;
  private capSeq = 0;
  private ciLogsSeq = 0;

  accounts = $state.raw<GitAccount[]>([]);
  providers = $state.raw<string[]>(['github', 'gitlab', 'bitbucket', 'gitea', 'forgejo', 'azuredevops']);
  prs = $state.raw<PullRequest[]>([]);
  prPage = $state(1);
  diffs = $state.raw<DiffFile[]>([]);
  thread = $state.raw<PullRequestThread | null>(null);
  loadingThread = $state(false);
  threadErr = $state('');
  inlineBusy = $state(false);
  scope = $state<ReviewScope>('all');
  selectedPR = $state.raw<PullRequest | null>(null);
  expandedDiffs = $state<Record<string, boolean>>({});
  fullPatchDiffs = $state<Record<string, boolean>>({});
  diffFilter = $state('');

  loadingAccounts = $state(false);
  loadingPRs = $state(false);
  loadingDiff = $state(false);
  errMsg = $state('');
  okMsg = $state('');
  accountErrors = $state.raw<AccountFetchError[]>([]);
  scopeErr = $state<ScopeErrorState | null>(null);
  removeTarget = $state<GitAccount | null>(null);
  dirtyCheckoutTarget = $state<DirtyCheckoutTarget | null>(null);
  worktreeCleanupTarget = $state<WorktreeCleanupTarget | null>(null);
  worktreeCleanupBusy = $state(false);
  checkingOutId = $state('');
  private createdWorktrees = new Map<string, WorktreeCleanupTarget>();

  capabilities = $state.raw<ReviewCapabilities | null>(null);
  actionBusy = $state('');
  approveDialogOpen = $state(false);
  approveBody = $state('');
  requestChangesDialogOpen = $state(false);
  requestChangesBody = $state('');
  requestChangesErr = $state('');
  commentDialogOpen = $state(false);
  commentBody = $state('');
  commentErr = $state('');
  mergeDialogOpen = $state(false);
  mergeMethod = $state<MergeMethod>('merge');
  ciLogsDialogOpen = $state(false);
  ciLogsTarget = $state.raw<PullRequest | null>(null);
  ciLogsText = $state('');
  ciLogsLoading = $state(false);
  ciLogsErr = $state('');

  searchQuery = $state('');
  filterAccountId = $state('');
  filterCI = $state<ReviewFilterCI>('all');
  hideDrafts = $state(false);
  sortBy = $state<ReviewSortBy>('updated');
  accountsDialogOpen = $state(false);

  anyActionDialogOpen = $derived(
    this.approveDialogOpen ||
      this.requestChangesDialogOpen ||
      this.commentDialogOpen ||
      this.mergeDialogOpen ||
      this.ciLogsDialogOpen ||
      this.worktreeCleanupTarget !== null,
  );

  siteByRemoteSlug = $derived.by(() => {
    const map = new Map<string, Site>();
    for (const s of this.opts.getSites()) {
      if (!s.git.remote) continue;
      const slug = normalizeRepoSlug(s.git.remote);
      if (slug && !map.has(slug)) map.set(slug, s);
    }
    return map;
  });

  matchedSiteByPR = $derived.by(() => {
    const map = new Map<string, Site | null>();
    for (const pr of this.prs) {
      const repoNorm = normalizeRepoSlug(pr.repo);
      map.set(pr.id, repoNorm ? (this.siteByRemoteSlug.get(repoNorm) ?? null) : null);
    }
    return map;
  });

  filteredPRs = $derived(
    filterAndSortPRs(this.prs, {
      searchQuery: this.searchQuery,
      filterAccountId: this.filterAccountId,
      filterCI: this.filterCI,
      hideDrafts: this.hideDrafts,
      sortBy: this.sortBy,
    }),
  );

  indexedFilteredDiffs = $derived.by<IndexedDiffItem[]>(() => {
    const q = this.diffFilter.trim().toLowerCase();
    const out: IndexedDiffItem[] = [];
    this.diffs.forEach((df, idx) => {
      if (!q || df.path.toLowerCase().includes(q)) {
        out.push({ df, key: diffKey(df, idx), counts: diffCounts(df) });
      }
    });
    return out;
  });

  constructor(opts: ReviewsControllerOptions) {
    this.opts = opts;
  }

  recordReviewError = (pr: PullRequest | null, err: unknown) => {
    const msg = String(err);
    this.okMsg = '';
    if (isScopeDeniedMessage(msg)) {
      this.scopeErr = { accountId: pr?.accountId ?? '', provider: pr?.provider ?? '', message: msg };
      this.errMsg = '';
    } else {
      this.scopeErr = null;
      this.errMsg = msg;
    }
    this.opts.onLog('reviews', 'err', msg);
  };

  openAccountsDialog = () => {
    this.accountsDialogOpen = true;
    this.opts.prepareAccountsOpen(this.accounts.length === 0);
  };

  openAccountForError = (accountId?: string) => {
    if (this.ciLogsDialogOpen) this.closeCILogs();
    const targetId = accountId ?? '';
    const acct = targetId ? this.accounts.find((a) => a.id === targetId) : undefined;
    if (acct) {
      this.accountsDialogOpen = true;
      this.opts.startEditAccount(acct);
    } else {
      this.openAccountsDialog();
    }
  };

  openAccountForScopeError = () => {
    this.openAccountForError(this.scopeErr?.accountId);
  };

  safeCopy = async (text: string, msg: string) => {
    const ok = await copyText(text);
    this.opts.onLog('reviews', ok ? 'ok' : 'warn', ok ? msg : 'Clipboard write failed — copy manually.');
  };

  clearFilters = () => {
    this.searchQuery = '';
    this.filterAccountId = '';
    this.filterCI = 'all';
    this.hideDrafts = false;
  };

  refresh = async (force = false, targetPage?: number) => {
    this.loadingAccounts = true;
    this.errMsg = '';
    this.accountErrors = [];
    try {
      const [nextAccounts, nextProviders] = await Promise.all([
        cachedFetch('reviews:accounts', 45_000, () => reviewsApi.listGitAccounts(), force),
        cachedFetch('reviews:providers', 60_000, () => reviewsApi.registeredGitProviders(), false),
      ]);
      this.accounts = nextAccounts;
      if (nextProviders.length > 0) this.providers = nextProviders;
      if (this.filterAccountId && !nextAccounts.some((a) => a.id === this.filterAccountId)) this.filterAccountId = '';
      if (nextAccounts.length === 0) {
        this.prsSeq++;
        this.prs = [];
        this.accountErrors = [];
        this.closeDiff();
        this.opts.prepareAccountsOpen(true);
      } else {
        await this.loadPRs(targetPage ?? this.prPage);
      }
    } catch (err) {
      this.errMsg = String(err);
      this.opts.onLog('reviews', 'err', this.errMsg);
    } finally {
      this.loadingAccounts = false;
    }
  };

  loadPRs = async (page = 1) => {
    if (this.accounts.length === 0) {
      this.prs = [];
      this.accountErrors = [];
      this.closeDiff();
      return;
    }
    const seq = ++this.prsSeq;
    const reqScope = this.scope;
    const targetPage = Math.max(1, page);
    this.prPage = targetPage;
    this.loadingPRs = true;
    this.errMsg = '';
    this.accountErrors = [];
    try {
      const batch = await reviewsApi.listPullRequestsDetailed(reqScope, targetPage);
      if (seq !== this.prsSeq) return;
      this.prs = batch.items ?? [];
      if (batch.errors && batch.errors.length > 0) {
        this.accountErrors = parseAccountFetchErrors(batch.errors, this.accounts);
        for (const msg of batch.errors) {
          this.opts.onLog('reviews', 'err', msg);
        }
      }
    } catch (err) {
      if (seq === this.prsSeq) this.errMsg = String(err);
    } finally {
      if (seq === this.prsSeq) this.loadingPRs = false;
    }
  };

  private loadCapabilities = async (accountId: string) => {
    const seq = ++this.capSeq;
    try {
      const caps = await reviewsApi.getReviewCapabilities(accountId);
      if (seq === this.capSeq) this.capabilities = caps;
    } catch {
      if (seq === this.capSeq) this.capabilities = null;
    }
  };

  loadThread = async (pr: PullRequest) => {
    const seq = ++this.threadSeq;
    this.loadingThread = true;
    this.threadErr = '';
    try {
      const next = await reviewsApi.getPullRequestThread(pr.accountId, pr.repo, pr.number);
      if (seq === this.threadSeq) this.thread = next;
    } catch (err) {
      if (seq === this.threadSeq) {
        this.thread = null;
        this.threadErr = String(err);
      }
    } finally {
      if (seq === this.threadSeq) this.loadingThread = false;
    }
  };

  postInlineComment = async (path: string, line: number, side: 'RIGHT' | 'LEFT', body: string): Promise<boolean> => {
    const pr = this.selectedPR;
    if (!pr || this.inlineBusy) return false;
    this.inlineBusy = true;
    this.errMsg = '';
    this.scopeErr = null;
    try {
      await reviewsApi.postInlineReviewComment(pr.accountId, pr.repo, pr.number, path, line, side, body);
      this.okMsg = `Posted inline comment on ${path}:${line}.`;
      this.opts.onLog('reviews', 'ok', this.okMsg);
      await this.loadThread(pr);
      return true;
    } catch (err) {
      this.recordReviewError(pr, err);
      return false;
    } finally {
      this.inlineBusy = false;
    }
  };

  viewDiff = async (pr: PullRequest) => {
    const seq = ++this.diffSeq;
    this.selectedPR = pr;
    this.diffs = [];
    this.thread = null;
    this.threadErr = '';
    this.diffFilter = '';
    this.expandedDiffs = {};
    this.fullPatchDiffs = {};
    this.capabilities = null;
    this.loadingDiff = true;
    this.errMsg = '';
    this.okMsg = '';
    this.scopeErr = null;
    void this.loadCapabilities(pr.accountId);
    void this.loadThread(pr);
    try {
      const next = await reviewsApi.getPullRequestDiff(pr.accountId, pr.repo, pr.number);
      if (seq === this.diffSeq) this.diffs = next;
    } catch (err) {
      if (seq === this.diffSeq) this.recordReviewError(pr, err);
    } finally {
      if (seq === this.diffSeq) this.loadingDiff = false;
    }
  };

  closeDiff = () => {
    this.diffSeq++;
    this.threadSeq++;
    this.capSeq++;
    this.selectedPR = null;
    this.diffs = [];
    this.thread = null;
    this.threadErr = '';
    this.loadingThread = false;
    this.capabilities = null;
    this.diffFilter = '';
    this.expandedDiffs = {};
    this.fullPatchDiffs = {};
    this.loadingDiff = false;
  };

  private runReviewAction = async (kind: string, fn: (pr: PullRequest) => Promise<string>, reloadAfter = false) => {
    const pr = this.selectedPR;
    if (!pr || this.actionBusy) return;
    this.actionBusy = kind;
    this.errMsg = '';
    this.okMsg = '';
    this.scopeErr = null;
    try {
      this.okMsg = await fn(pr);
      this.opts.onLog('reviews', 'ok', this.okMsg);
      if (reloadAfter) await this.loadPRs(this.prPage);
    } catch (err) {
      this.recordReviewError(pr, err);
    } finally {
      this.actionBusy = '';
    }
  };

  submitApprove = () => {
    const body = this.approveBody.trim();
    void this.runReviewAction(
      'approve',
      async (pr) => {
        try {
          await reviewsApi.approvePR(pr.accountId, pr.repo, pr.number, body);
          this.approveBody = '';
          return `Approved ${pr.repo}${pr.provider === 'gitlab' ? '!' : '#'}${pr.number}.`;
        } finally {
          this.approveDialogOpen = false;
        }
      },
      true,
    );
  };

  submitRequestChanges = () => {
    const body = this.requestChangesBody.trim();
    if (!body) return void (this.requestChangesErr = 'Enter a comment describing the requested changes.');
    this.requestChangesErr = '';
    void this.runReviewAction(
      'request_changes',
      async (pr) => {
        try {
          await reviewsApi.requestChangesPR(pr.accountId, pr.repo, pr.number, body);
          this.requestChangesBody = '';
          return pr.provider === 'gitlab'
            ? `Posted change-request note on ${pr.repo}!${pr.number}.`
            : `Requested changes on ${pr.repo}#${pr.number}.`;
        } finally {
          this.requestChangesDialogOpen = false;
        }
      },
      true,
    );
  };

  submitComment = () => {
    const body = this.commentBody.trim();
    if (!body) return void (this.commentErr = 'Enter a comment message.');
    this.commentErr = '';
    void this.runReviewAction('comment', async (pr) => {
      try {
        await reviewsApi.postPRComment(pr.accountId, pr.repo, pr.number, body);
        this.commentBody = '';
        void this.loadThread(pr);
        return `Posted comment on ${pr.repo}${pr.provider === 'gitlab' ? '!' : '#'}${pr.number}.`;
      } finally {
        this.commentDialogOpen = false;
      }
    });
  };

  submitMerge = () => {
    const method = this.mergeMethod;
    void this.runReviewAction(
      'merge',
      async (pr) => {
        try {
          await reviewsApi.mergePR(pr.accountId, pr.repo, pr.number, method);
          this.closeDiff();
          void this.promptPostMergeWorktreeCleanup(pr);
          return `Merged ${pr.repo}${pr.provider === 'gitlab' ? '!' : '#'}${pr.number} (${method}).`;
        } finally {
          this.mergeDialogOpen = false;
        }
      },
      true,
    );
  };

  private promptPostMergeWorktreeCleanup = async (pr: PullRequest) => {
    const tracked = this.createdWorktrees.get(pr.id);
    if (tracked) {
      this.worktreeCleanupTarget = tracked;
      return;
    }
    const match = this.matchedSiteByPR.get(pr.id) ?? null;
    if (!match || !pr.headBranch) return;
    try {
      const wts = await reviewsApi.listReviewWorktrees(match.path);
      const linked = wts.find((w) => !w.isMain && w.branch === pr.headBranch);
      if (linked) {
        this.worktreeCleanupTarget = {
          repoDir: match.path,
          siteDomain: match.domain,
          branch: pr.headBranch,
          worktreePath: linked.path,
        };
      }
    } catch {
      // Best-effort post-merge check.
    }
  };

  confirmWorktreeCleanup = async (force = false) => {
    const tgt = this.worktreeCleanupTarget;
    if (!tgt || this.worktreeCleanupBusy) return;
    this.worktreeCleanupBusy = true;
    this.errMsg = '';
    try {
      await reviewsApi.removeReviewWorktree(tgt.repoDir, tgt.worktreePath, force);
      for (const [k, v] of this.createdWorktrees.entries()) {
        if (v.worktreePath === tgt.worktreePath) this.createdWorktrees.delete(k);
      }
      this.worktreeCleanupTarget = null;
      this.okMsg = `Removed review worktree for ${tgt.branch}.`;
      this.opts.onLog('reviews', 'ok', `removed review worktree ${tgt.worktreePath}`);
      this.opts.onSitesChanged?.();
    } catch (err) {
      this.errMsg = `Failed to remove worktree: ${String(err)}`;
      this.opts.onLog('reviews', 'err', this.errMsg);
    } finally {
      this.worktreeCleanupBusy = false;
    }
  };

  openCILogs = async (pr: PullRequest) => {
    this.ciLogsTarget = pr;
    this.ciLogsDialogOpen = true;
    await this.fetchCILogs(pr);
  };

  fetchCILogs = async (pr: PullRequest) => {
    const seq = ++this.ciLogsSeq;
    this.ciLogsLoading = true;
    this.ciLogsErr = '';
    this.ciLogsText = '';
    try {
      const text = await reviewsApi.getPRChecksLogs(pr.accountId, pr.repo, pr.number);
      if (seq === this.ciLogsSeq) this.ciLogsText = text;
    } catch (err) {
      if (seq !== this.ciLogsSeq) return;
      const msg = String(err);
      this.ciLogsErr = msg;
      if (isScopeDeniedMessage(msg)) {
        this.scopeErr = { accountId: pr.accountId, provider: pr.provider, message: msg };
      }
      this.opts.onLog('reviews', 'err', msg);
    } finally {
      if (seq === this.ciLogsSeq) this.ciLogsLoading = false;
    }
  };

  closeCILogs = () => {
    this.ciLogsSeq++;
    this.ciLogsDialogOpen = false;
    this.ciLogsLoading = false;
  };

  setAllDiffs = (expanded: boolean) => {
    const next: Record<string, boolean> = {};
    for (const item of this.indexedFilteredDiffs) next[item.key] = expanded;
    this.expandedDiffs = next;
  };

  performCheckout = async (pr: PullRequest, match: Site) => {
    this.checkingOutId = pr.id;
    this.errMsg = '';
    try {
      await reviewsApi.checkoutBranch(match.path, pr.headBranch);
      this.opts.onLog('reviews', 'ok', `checked out ${pr.headBranch} in ${match.domain}`);
      this.opts.onSitesChanged?.();
    } catch (err) {
      this.errMsg = `Checkout failed for ${match.domain}: ${String(err)}`;
      this.opts.onLog('reviews', 'err', this.errMsg);
    } finally {
      this.checkingOutId = '';
    }
  };

  performWorktreeCheckout = async (pr: PullRequest, match: Site) => {
    this.checkingOutId = pr.id;
    this.errMsg = '';
    try {
      const wtPath = await reviewsApi.checkoutBranchWorktree(match.path, pr.headBranch);
      this.createdWorktrees.set(pr.id, {
        repoDir: match.path,
        siteDomain: match.domain,
        branch: pr.headBranch,
        worktreePath: wtPath,
      });
      this.okMsg = `Checked out ${pr.headBranch} in new worktree: ${wtPath}`;
      this.opts.onLog('reviews', 'ok', this.okMsg);
      this.opts.onSitesChanged?.();
    } catch (err) {
      this.errMsg = `Worktree checkout failed for ${match.domain}: ${String(err)}`;
      this.opts.onLog('reviews', 'err', this.errMsg);
    } finally {
      this.checkingOutId = '';
    }
  };

  requestWorktreeCheckout = (pr: PullRequest) => {
    const match = this.matchedSiteByPR.get(pr.id) ?? null;
    if (!match) {
      this.errMsg = `No local site matched remote ${pr.repo}.`;
      this.opts.onLog('reviews', 'warn', this.errMsg);
      return;
    }
    void this.performWorktreeCheckout(pr, match);
  };

  requestCheckout = (pr: PullRequest) => {
    const match = this.matchedSiteByPR.get(pr.id) ?? null;
    if (!match) {
      this.errMsg = `No local site matched remote ${pr.repo}.`;
      this.opts.onLog('reviews', 'warn', this.errMsg);
      return;
    }
    if (match.git.dirty > 0) return void (this.dirtyCheckoutTarget = { pr, site: match });
    void this.performCheckout(pr, match);
  };

  openInBrowser = async (pr: PullRequest) => {
    if (!pr.webUrl) return;
    try {
      await coreApi.openURL(pr.webUrl);
    } catch (err) {
      this.errMsg = String(err);
      this.opts.onLog('reviews', 'err', this.errMsg);
    }
  };

  confirmRemoveAccount = async () => {
    const tgt = this.removeTarget;
    this.removeTarget = null;
    if (!tgt) return;
    try {
      await reviewsApi.deleteGitAccount(tgt.id);
      invalidateCache('reviews:accounts');
      if (this.opts.getEditingAcctId() === tgt.id) this.opts.resetAccountsForm();
      this.prs = this.prs.filter((p) => p.accountId !== tgt.id);
      this.accountErrors = this.accountErrors.filter((e) => e.accountId !== tgt.id);
      if (this.selectedPR?.accountId === tgt.id) this.closeDiff();
      this.opts.onLog('reviews', 'ok', `removed ${tgt.label}`);
      await this.refresh(true, 1);
    } catch (err) {
      this.errMsg = String(err);
      this.opts.onLog('reviews', 'err', String(err));
    }
  };
}
