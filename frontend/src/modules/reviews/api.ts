import * as wailsReviews from '../../../bindings/github.com/dev0hq/dev0/internal/app/reviewsapi';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type {
  DiffFile,
  GitAccount,
  PullRequest,
  PullRequestBatch,
  PullRequestThread,
  ReviewCapabilities,
} from '../../lib/types';

export type { ReviewCapabilities };

export interface GitAccountTestResult {
  ok: boolean;
  username?: string;
  openCount: number;
  error?: string;
}

export interface ReviewWorktreeInfo {
  path: string;
  head: string;
  branch: string;
  detached: boolean;
  bare: boolean;
  locked: boolean;
  prunable: boolean;
  isMain: boolean;
}

export interface CheckAnnotation {
  path: string;
  startLine: number;
  endLine: number;
  level: 'notice' | 'warning' | 'failure' | string;
  title?: string;
  message: string;
  checkName?: string;
}

export interface CheckRun {
  id: string;
  name: string;
  status: string;
  conclusion?: string;
  startedAt?: string;
  completedAt?: string;
  htmlUrl?: string;
  summary?: string;
  annotationsCount: number;
}

export interface PRChecksSummary {
  headSha?: string;
  status: 'pending' | 'success' | 'failure' | 'unknown' | string;
  totalCount: number;
  passedCount: number;
  failedCount: number;
  pendingCount: number;
  runs: CheckRun[];
  annotations: CheckAnnotation[];
}

export interface DraftReviewComment {
  path: string;
  line: number;
  side?: 'RIGHT' | 'LEFT' | string;
  body: string;
}

export interface DraftReviewRequest {
  event: 'COMMENT' | 'APPROVE' | 'REQUEST_CHANGES' | string;
  body?: string;
  comments?: DraftReviewComment[];
}

export interface PullRequestCursorBatch {
  items: PullRequest[];
  errors?: string[];
  nextCursor?: string;
  hasMore: boolean;
  fromCache?: boolean;
  cachedAt?: string;
}

export const reviewsApi = {
  listGitAccounts: () =>
    invoke<GitAccount[]>(
      'ReviewsAPI',
      'ListGitAccounts',
      () => wailsReviews.ListGitAccounts(),
      () => [],
    ),
  saveGitAccount: (acct: GitAccount, pat: string) =>
    invoke<GitAccount>('ReviewsAPI', 'SaveGitAccount', () =>
      wailsReviews.SaveGitAccount(acct as unknown as wstore.GitAccount, pat),
    ),
  deleteGitAccount: (id: string) =>
    invoke<void>('ReviewsAPI', 'DeleteGitAccount', () => wailsReviews.DeleteGitAccount(id)),
  testGitAccount: (acct: GitAccount, pat: string) =>
    invoke<GitAccountTestResult>('ReviewsAPI', 'TestGitAccount', () =>
      wailsReviews.TestGitAccount(acct as unknown as wstore.GitAccount, pat),
    ),
  listPullRequests: (scope: string) =>
    invoke<PullRequest[]>(
      'ReviewsAPI',
      'ListPullRequests',
      () => wailsReviews.ListPullRequests(scope),
      () => [],
    ),
  listPullRequestsDetailed: (scope: string, page = 1) =>
    invoke<PullRequestBatch>(
      'ReviewsAPI',
      'ListPullRequestsDetailed',
      () => wailsReviews.ListPullRequestsDetailed(scope, page),
      () => ({ items: [], page }),
    ),
  registeredGitProviders: () =>
    invoke<string[]>(
      'ReviewsAPI',
      'RegisteredGitProviders',
      () => wailsReviews.RegisteredGitProviders(),
      () => ['github', 'gitlab', 'bitbucket', 'gitea', 'forgejo', 'azuredevops'],
    ),
  getPullRequestDiff: (accountId: string, repo: string, num: number) =>
    invoke<DiffFile[]>('ReviewsAPI', 'GetPullRequestDiff', () => wailsReviews.GetPullRequestDiff(accountId, repo, num)),
  getPullRequestThread: (accountId: string, repo: string, num: number) =>
    invoke<PullRequestThread>('ReviewsAPI', 'GetPullRequestThread', () =>
      wailsReviews.GetPullRequestThread(accountId, repo, num),
    ),
  postInlineReviewComment: (
    accountId: string,
    repo: string,
    num: number,
    path: string,
    line: number,
    side: 'RIGHT' | 'LEFT',
    body: string,
  ) =>
    invoke<void>('ReviewsAPI', 'PostInlineReviewComment', () =>
      wailsReviews.PostInlineReviewComment(accountId, repo, num, path, line, side, body),
    ),
  getReviewCapabilities: (accountId: string) =>
    invoke<ReviewCapabilities>(
      'ReviewsAPI',
      'GetReviewCapabilities',
      () => wailsReviews.GetReviewCapabilities(accountId),
      () => ({
        canApprove: false,
        canRequestChanges: false,
        canComment: false,
        canMerge: false,
        canViewCILogs: false,
        canResolveThreads: false,
        notes: 'Requires desktop runtime',
      }),
    ),
  approvePR: (accountId: string, repo: string, num: number, body = '') =>
    invoke<void>('ReviewsAPI', 'ApprovePR', () => wailsReviews.ApprovePR(accountId, repo, num, body)),
  requestChangesPR: (accountId: string, repo: string, num: number, body: string) =>
    invoke<void>('ReviewsAPI', 'RequestChangesPR', () => wailsReviews.RequestChangesPR(accountId, repo, num, body)),
  postPRComment: (accountId: string, repo: string, num: number, body: string) =>
    invoke<void>('ReviewsAPI', 'PostPRComment', () => wailsReviews.PostPRComment(accountId, repo, num, body)),
  mergePR: (accountId: string, repo: string, num: number, method: '' | 'merge' | 'squash' | 'rebase') =>
    invoke<void>('ReviewsAPI', 'MergePR', () => wailsReviews.MergePR(accountId, repo, num, method)),
  getPRChecksLogs: (accountId: string, repo: string, num: number) =>
    invoke<string>('ReviewsAPI', 'GetPRChecksLogs', () => wailsReviews.GetPRChecksLogs(accountId, repo, num)),
  checkoutBranch: (dir: string, branch: string) =>
    invoke<string>('ReviewsAPI', 'CheckoutBranch', () => wailsReviews.CheckoutBranch(dir, branch)),
  checkoutBranchWorktree: (dir: string, branch: string) =>
    invoke<string>('ReviewsAPI', 'CheckoutBranchWorktree', () => wailsReviews.CheckoutBranchWorktree(dir, branch)),
  listReviewWorktrees: (dir: string) =>
    invoke<ReviewWorktreeInfo[]>(
      'ReviewsAPI',
      'ListReviewWorktrees',
      () => wailsReviews.ListReviewWorktrees(dir),
      () => [],
    ),
  removeReviewWorktree: (repoDir: string, worktreePath: string, force = false) =>
    invoke<void>('ReviewsAPI', 'RemoveReviewWorktree', () =>
      wailsReviews.RemoveReviewWorktree(repoDir, worktreePath, force),
    ),
  listCachedPullRequests: (scope: string) =>
    invoke<PullRequestCursorBatch>(
      'ReviewsAPI',
      'ListCachedPullRequests',
      () => wailsReviews.ListCachedPullRequests(scope),
      () => ({ items: [], hasMore: false, fromCache: true }),
    ),
  listPullRequestsCursor: (scope: string, cursor = '', limit = 30) =>
    invoke<PullRequestCursorBatch>(
      'ReviewsAPI',
      'ListPullRequestsCursor',
      () => wailsReviews.ListPullRequestsCursor(scope, cursor, limit),
      () => ({ items: [], hasMore: false }),
    ),
  listPRCheckAnnotations: (accountId: string, repo: string, num: number) =>
    invoke<CheckAnnotation[]>(
      'ReviewsAPI',
      'ListPRCheckAnnotations',
      () => wailsReviews.ListPRCheckAnnotations(accountId, repo, num),
      () => [],
    ),
  getPRChecks: (accountId: string, repo: string, num: number) =>
    invoke<PRChecksSummary>(
      'ReviewsAPI',
      'GetPRChecks',
      () =>
        (
          wailsReviews as unknown as {
            GetPRChecks: (a: string, r: string, n: number) => Promise<PRChecksSummary>;
          }
        ).GetPRChecks(accountId, repo, num),
      () => ({
        status: 'unknown',
        totalCount: 0,
        passedCount: 0,
        failedCount: 0,
        pendingCount: 0,
        runs: [],
        annotations: [],
      }),
    ),
  setPRThreadResolved: (accountId: string, repo: string, num: number, threadId: string, resolved: boolean) =>
    invoke<void>('ReviewsAPI', 'SetPRThreadResolved', () =>
      (
        wailsReviews as unknown as {
          SetPRThreadResolved: (a: string, r: string, n: number, t: string, res: boolean) => Promise<void>;
        }
      ).SetPRThreadResolved(accountId, repo, num, threadId, resolved),
    ),
  submitDraftReview: (accountId: string, repo: string, num: number, req: DraftReviewRequest) =>
    invoke<void>('ReviewsAPI', 'SubmitDraftReview', () =>
      (
        wailsReviews as unknown as {
          SubmitDraftReview: (a: string, r: string, n: number, q: DraftReviewRequest) => Promise<void>;
        }
      ).SubmitDraftReview(accountId, repo, num, req),
    ),
};
