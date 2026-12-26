import { reviewsApi } from '../../modules/reviews/api';
import { sitesApi, type WorktreeStack } from '../../modules/sites/api';
import type { PullRequest, Site } from '../../lib/types';
import { worktreeSlug } from '../sites/sitesViewHelpers';
import {
  isScopeDeniedMessage,
  type DirtyCheckoutTarget,
  type MergeMethod,
  type ScopeErrorState,
  type WorktreeCleanupTarget,
} from './reviewsHelpers';

export interface ReviewsActionHost {
  getSelectedPR: () => PullRequest | null;
  getMatchedSite: (prId: string) => Site | null;
  getPrPage: () => number;
  setErrMsg: (msg: string) => void;
  setOkMsg: (msg: string) => void;
  setScopeErr: (err: ScopeErrorState | null) => void;
  recordReviewError: (pr: PullRequest | null, err: unknown) => void;
  loadPRs: (page?: number) => Promise<void>;
  loadThread: (pr: PullRequest) => Promise<void>;
  closeDiff: () => void;
  onLog: (source: string, level: string, message: string) => void;
  onSitesChanged?: () => void;
}

export class ReviewsActionsState {
  private readonly host: ReviewsActionHost;
  private ciLogsSeq = 0;
  private createdWorktrees = new Map<string, WorktreeCleanupTarget>();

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

  dirtyCheckoutTarget = $state<DirtyCheckoutTarget | null>(null);
  worktreeCleanupTarget = $state<WorktreeCleanupTarget | null>(null);
  worktreeCleanupBusy = $state(false);
  checkingOutId = $state('');
  worktreeStacks = $state.raw<WorktreeStack[]>([]);
  stackDialogTarget = $state<{ pr: PullRequest; site: Site } | null>(null);
  stackTeardownTarget = $state<WorktreeStack | null>(null);
  stackTeardownBusy = $state(false);
  stackTeardownErr = $state('');

  anyActionDialogOpen = $derived(
    this.approveDialogOpen ||
      this.requestChangesDialogOpen ||
      this.commentDialogOpen ||
      this.mergeDialogOpen ||
      this.ciLogsDialogOpen ||
      this.worktreeCleanupTarget !== null ||
      this.stackDialogTarget !== null ||
      this.stackTeardownTarget !== null,
  );

  constructor(host: ReviewsActionHost) {
    this.host = host;
  }

  private runReviewAction = async (kind: string, fn: (pr: PullRequest) => Promise<string>, reloadAfter = false) => {
    const pr = this.host.getSelectedPR();
    if (!pr || this.actionBusy) return;
    this.actionBusy = kind;
    this.host.setErrMsg('');
    this.host.setOkMsg('');
    this.host.setScopeErr(null);
    try {
      const ok = await fn(pr);
      this.host.setOkMsg(ok);
      this.host.onLog('reviews', 'ok', ok);
      if (reloadAfter) await this.host.loadPRs(this.host.getPrPage());
    } catch (err) {
      this.host.recordReviewError(pr, err);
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
        void this.host.loadThread(pr);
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
          this.host.closeDiff();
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
    const match = this.host.getMatchedSite(pr.id);
    if (match && pr.headBranch) {
      await this.loadWorktreeStacks();
      const stack = this.findStackForPR(pr, match);
      if (stack) {
        try {
          const prompt = await sitesApi.getWorktreeTeardownPrompt(stack.id, true);
          if (prompt.promptOnPrClose || prompt.hasClonedDb || prompt.hasRedisPrefix || prompt.hasPreTeardown) {
            this.requestTeardownStack(stack);
            return;
          }
        } catch {
          this.requestTeardownStack(stack);
          return;
        }
        this.requestTeardownStack(stack);
        return;
      }
    }
    const tracked = this.createdWorktrees.get(pr.id);
    if (tracked) {
      this.worktreeCleanupTarget = tracked;
      return;
    }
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
    this.host.setErrMsg('');
    try {
      await reviewsApi.removeReviewWorktree(tgt.repoDir, tgt.worktreePath, force);
      for (const [k, v] of this.createdWorktrees.entries()) {
        if (v.worktreePath === tgt.worktreePath) this.createdWorktrees.delete(k);
      }
      this.worktreeCleanupTarget = null;
      this.host.setOkMsg(`Removed review worktree for ${tgt.branch}.`);
      this.host.onLog('reviews', 'ok', `removed review worktree ${tgt.worktreePath}`);
      this.host.onSitesChanged?.();
    } catch (err) {
      const msg = `Failed to remove worktree: ${String(err)}`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'err', msg);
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
        this.host.setScopeErr({ accountId: pr.accountId, provider: pr.provider, message: msg });
      }
      this.host.onLog('reviews', 'err', msg);
    } finally {
      if (seq === this.ciLogsSeq) this.ciLogsLoading = false;
    }
  };

  closeCILogs = () => {
    this.ciLogsSeq++;
    this.ciLogsDialogOpen = false;
    this.ciLogsLoading = false;
  };

  performCheckout = async (pr: PullRequest, match: Site) => {
    this.checkingOutId = pr.id;
    this.host.setErrMsg('');
    try {
      await reviewsApi.checkoutBranch(match.path, pr.headBranch);
      this.host.onLog('reviews', 'ok', `checked out ${pr.headBranch} in ${match.domain}`);
      this.host.onSitesChanged?.();
    } catch (err) {
      const msg = `Checkout failed for ${match.domain}: ${String(err)}`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'err', msg);
    } finally {
      this.checkingOutId = '';
    }
  };

  performWorktreeCheckout = async (pr: PullRequest, match: Site) => {
    this.checkingOutId = pr.id;
    this.host.setErrMsg('');
    try {
      const wtPath = await reviewsApi.checkoutBranchWorktree(match.path, pr.headBranch);
      this.createdWorktrees.set(pr.id, {
        repoDir: match.path,
        siteDomain: match.domain,
        branch: pr.headBranch,
        worktreePath: wtPath,
      });
      const msg = `Checked out ${pr.headBranch} in new worktree: ${wtPath}`;
      this.host.setOkMsg(msg);
      this.host.onLog('reviews', 'ok', msg);
      this.host.onSitesChanged?.();
    } catch (err) {
      const msg = `Worktree checkout failed for ${match.domain}: ${String(err)}`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'err', msg);
    } finally {
      this.checkingOutId = '';
    }
  };

  requestWorktreeCheckout = (pr: PullRequest) => {
    const match = this.host.getMatchedSite(pr.id);
    if (!match) {
      const msg = `No local site matched remote ${pr.repo}.`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'warn', msg);
      return;
    }
    void this.performWorktreeCheckout(pr, match);
  };

  requestCheckout = (pr: PullRequest) => {
    const match = this.host.getMatchedSite(pr.id);
    if (!match) {
      const msg = `No local site matched remote ${pr.repo}.`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'warn', msg);
      return;
    }
    if (match.git.dirty > 0) return void (this.dirtyCheckoutTarget = { pr, site: match });
    void this.performCheckout(pr, match);
  };

  loadWorktreeStacks = async () => {
    try {
      this.worktreeStacks = await sitesApi.listWorktreeStacks('');
    } catch {
      // Keep previous list on transient refresh failure.
    }
  };

  findStackForPR = (pr: PullRequest, site: Site | null): WorktreeStack | null => {
    if (!site || !pr.headBranch) return null;
    const siteDomain = site.domain.toLowerCase();
    const branch = pr.headBranch.trim();
    const slug = worktreeSlug(branch);
    return (
      this.worktreeStacks.find(
        (s) => s.siteDomain.toLowerCase() === siteDomain && (s.branch === branch || s.slug === slug),
      ) ?? null
    );
  };

  openLaunchStack = (pr: PullRequest) => {
    const match = this.host.getMatchedSite(pr.id);
    if (!match) {
      const msg = `No local site matched remote ${pr.repo}.`;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'warn', msg);
      return;
    }
    if (!pr.headBranch) {
      this.host.setErrMsg('Pull request has no head branch.');
      return;
    }
    this.stackDialogTarget = { pr, site: match };
  };

  closeLaunchStack = () => {
    this.stackDialogTarget = null;
  };

  handleStackProvisioned = (stack: WorktreeStack) => {
    this.host.setErrMsg('');
    const msg = `Launched worktree stack ${stack.domain}${stack.clonedDb ? ` (DB: ${stack.clonedDb})` : ''}.`;
    this.host.setOkMsg(msg);
    this.host.onLog('reviews', 'ok', msg);
    void this.loadWorktreeStacks();
    this.host.onSitesChanged?.();
  };

  requestTeardownStack = (stack: WorktreeStack) => {
    this.stackTeardownErr = '';
    this.stackTeardownTarget = stack;
  };

  cancelTeardownStack = () => {
    this.stackTeardownTarget = null;
    this.stackTeardownErr = '';
  };

  confirmTeardownStack = async (force: boolean) => {
    const tgt = this.stackTeardownTarget;
    if (!tgt || this.stackTeardownBusy) return;
    this.stackTeardownBusy = true;
    this.stackTeardownErr = '';
    this.host.setErrMsg('');
    try {
      await sitesApi.teardownWorktreeStackWithOptions(tgt.id, force, false, false, '');
      this.stackTeardownTarget = null;
      const msg = `Tore down worktree stack ${tgt.domain}.`;
      this.host.setOkMsg(msg);
      this.host.onLog('reviews', 'ok', msg);
      void this.loadWorktreeStacks();
      this.host.onSitesChanged?.();
    } catch (err) {
      const msg = `Teardown failed: ${String(err)}`;
      this.stackTeardownErr = msg;
      this.host.setErrMsg(msg);
      this.host.onLog('reviews', 'err', msg);
    } finally {
      this.stackTeardownBusy = false;
    }
  };
}
