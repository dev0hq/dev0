import { coreApi } from '../../lib/coreApi';
import { cachedFetch, invalidateCache } from '../../lib/ttlCache';
import { copyText, loadPref, savePref } from '../../lib/ui';
import { reviewsApi, type CheckAnnotation, type ReviewCapabilities } from '../../modules/reviews/api';
import type { DiffFile, GitAccount, PullRequest, PullRequestThread, Site } from '../../lib/types';
import { ReviewsActionsState } from './reviewsActions.svelte';
import {
  diffCounts,
  diffKey,
  filterAndSortPRs,
  isScopeDeniedMessage,
  normalizeRepoSlug,
  parseAccountFetchErrors,
  type AccountFetchError,
  type IndexedDiffItem,
  type ReviewFilterCI,
  type ReviewScope,
  type ReviewSortBy,
  type ScopeErrorState,
} from './reviewsHelpers';

export interface ReviewsControllerOptions {
  getSites: () => Site[];
  onLog: (source: string, level: string, message: string) => void;
  onSitesChanged?: () => void;
  onAwaitingCountChange?: (count: number) => void;
  prepareAccountsOpen: (forceOpenForm?: boolean) => void;
  startEditAccount: (acct: GitAccount) => void;
  getEditingAcctId: () => string;
  resetAccountsForm: () => void;
}

const ETAG_POLL_INTERVAL_MS = 60_000;

export class ReviewsController {
  private readonly opts: ReviewsControllerOptions;
  private prsSeq = 0;
  private diffSeq = 0;
  private threadSeq = 0;
  private capSeq = 0;
  private pollTimer: ReturnType<typeof setTimeout> | null = null;
  private pollRunning = false;
  private destroyed = false;

  readonly actions: ReviewsActionsState;

  accounts = $state.raw<GitAccount[]>([]);
  providers = $state.raw<string[]>(['github', 'gitlab', 'bitbucket', 'gitea', 'forgejo', 'azuredevops']);
  prs = $state.raw<PullRequest[]>([]);
  prPage = $state(1);
  private pageCursors = new Map<string, string>();
  hasMore = $state(false);
  diffs = $state.raw<DiffFile[]>([]);
  checkAnnotations = $state.raw<CheckAnnotation[]>([]);
  fromCache = $state(false);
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

  capabilities = $state.raw<ReviewCapabilities | null>(null);
  autoRefresh = $state(loadPref('reviewsAutoRefresh', 'false') === 'true');
  awaitingCount = $state(0);

  searchQuery = $state('');
  filterAccountId = $state('');
  filterCI = $state<ReviewFilterCI>('all');
  hideDrafts = $state(false);
  sortBy = $state<ReviewSortBy>('updated');
  accountsDialogOpen = $state(false);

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
    this.actions = new ReviewsActionsState({
      getSelectedPR: () => this.selectedPR,
      getMatchedSite: (prId) => this.matchedSiteByPR.get(prId) ?? null,
      getPrPage: () => this.prPage,
      setErrMsg: (msg) => (this.errMsg = msg),
      setOkMsg: (msg) => (this.okMsg = msg),
      setScopeErr: (err) => (this.scopeErr = err),
      recordReviewError: this.recordReviewError,
      loadPRs: this.loadPRs,
      loadThread: this.loadThread,
      closeDiff: this.closeDiff,
      onLog: opts.onLog,
      onSitesChanged: opts.onSitesChanged,
    });
  }

  private setAwaitingCount = (count: number) => {
    const clean = Math.max(0, Math.floor(count));
    this.awaitingCount = clean;
    this.opts.onAwaitingCountChange?.(clean);
  };

  toggleAutoRefresh = () => {
    this.autoRefresh = !this.autoRefresh;
    savePref('reviewsAutoRefresh', String(this.autoRefresh));
    if (this.autoRefresh) {
      this.scheduleNextPoll();
      this.opts.onLog('reviews', 'info', 'Enabled ETag background refresh (paused when unfocused).');
    } else {
      this.clearPollTimer();
      this.opts.onLog('reviews', 'info', 'Disabled background refresh.');
    }
  };

  private clearPollTimer = () => {
    if (this.pollTimer !== null) {
      clearTimeout(this.pollTimer);
      this.pollTimer = null;
    }
  };

  private isWindowFocused = (): boolean => {
    if (typeof document === 'undefined') return true;
    if (document.visibilityState === 'hidden') return false;
    return typeof document.hasFocus === 'function' ? document.hasFocus() : true;
  };

  scheduleNextPoll = () => {
    this.clearPollTimer();
    if (this.destroyed || !this.autoRefresh || this.accounts.length === 0) return;
    if (!this.isWindowFocused()) return;
    this.pollTimer = setTimeout(() => {
      this.pollTimer = null;
      void this.runBackgroundETagPoll();
    }, ETAG_POLL_INTERVAL_MS);
  };

  handleFocusChange = () => {
    if (this.destroyed || !this.autoRefresh) return;
    if (this.isWindowFocused()) {
      this.scheduleNextPoll();
    } else {
      this.clearPollTimer();
    }
  };

  destroy = () => {
    this.destroyed = true;
    this.clearPollTimer();
  };

  private runBackgroundETagPoll = async () => {
    if (this.destroyed || !this.autoRefresh || this.pollRunning || this.accounts.length === 0) return;
    if (!this.isWindowFocused()) return;
    this.pollRunning = true;
    try {
      const reviewBatch = await reviewsApi.listPullRequestsCursor('review', '', 30);
      if (this.destroyed) return;
      const items = reviewBatch.items ?? [];
      this.setAwaitingCount(items.length);
      if (this.scope === 'review' && this.prPage === 1 && !this.loadingPRs) {
        this.prs = items;
        this.hasMore = Boolean(reviewBatch.hasMore);
        if (reviewBatch.nextCursor) this.pageCursors.set('review:2', reviewBatch.nextCursor);
      }
    } catch {
      // Background conditional poll stays silent; manual refresh surfaces errors.
    } finally {
      this.pollRunning = false;
      this.scheduleNextPoll();
    }
  };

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
    if (this.actions.ciLogsDialogOpen) this.actions.closeCILogs();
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
        this.setAwaitingCount(0);
        this.clearPollTimer();
        this.closeDiff();
        this.opts.prepareAccountsOpen(true);
      } else {
        await this.loadPRs(targetPage ?? this.prPage);
        this.scheduleNextPoll();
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
      this.setAwaitingCount(0);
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
    if (targetPage === 1 && this.prs.length === 0) {
      void reviewsApi
        .listCachedPullRequests(reqScope)
        .then((cached) => {
          if (seq === this.prsSeq && this.loadingPRs && (cached.items?.length ?? 0) > 0) {
            this.prs = cached.items;
            this.fromCache = true;
          }
        })
        .catch(() => undefined);
    }
    try {
      const cursor = targetPage === 1 ? '' : (this.pageCursors.get(`${reqScope}:${targetPage}`) ?? String(targetPage));
      const batch = await reviewsApi.listPullRequestsCursor(reqScope, cursor, 30);
      if (seq !== this.prsSeq) return;
      this.prs = batch.items ?? [];
      this.hasMore = Boolean(batch.hasMore);
      if (batch.nextCursor) {
        this.pageCursors.set(`${reqScope}:${targetPage + 1}`, batch.nextCursor);
      } else {
        this.pageCursors.delete(`${reqScope}:${targetPage + 1}`);
      }
      this.fromCache = false;
      if (reqScope === 'review' && targetPage === 1) {
        this.setAwaitingCount(this.prs.length);
      }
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
    this.checkAnnotations = [];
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
    void reviewsApi
      .listPRCheckAnnotations(pr.accountId, pr.repo, pr.number)
      .then((anns) => {
        if (seq === this.diffSeq) this.checkAnnotations = anns;
      })
      .catch(() => {
        if (seq === this.diffSeq) this.checkAnnotations = [];
      });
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
    this.checkAnnotations = [];
    this.thread = null;
    this.threadErr = '';
    this.loadingThread = false;
    this.capabilities = null;
    this.diffFilter = '';
    this.expandedDiffs = {};
    this.fullPatchDiffs = {};
    this.loadingDiff = false;
  };

  setAllDiffs = (expanded: boolean) => {
    const next: Record<string, boolean> = {};
    for (const item of this.indexedFilteredDiffs) next[item.key] = expanded;
    this.expandedDiffs = next;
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
