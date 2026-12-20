import * as wailsReviews from '../../../bindings/github.com/dev0hq/dev0/internal/app/reviewsapi';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type { DiffFile, GitAccount, PullRequest, PullRequestBatch } from '../../lib/types';

// Temporary local mirror until @integrator moves ReviewCapabilities into types.ts and regenerates bindings.
export interface ReviewCapabilities {
  canApprove: boolean;
  canRequestChanges: boolean;
  canComment: boolean;
  canMerge: boolean;
  canViewCILogs: boolean;
  notes?: string;
}

interface ReviewsWriteBindings {
  GetReviewCapabilities: (accountId: string) => Promise<ReviewCapabilities>;
  ApprovePR: (accountId: string, repo: string, number: number, body: string) => Promise<void>;
  RequestChangesPR: (accountId: string, repo: string, number: number, body: string) => Promise<void>;
  PostPRComment: (accountId: string, repo: string, number: number, body: string) => Promise<void>;
  MergePR: (accountId: string, repo: string, number: number, method: string) => Promise<void>;
  GetPRChecksLogs: (accountId: string, repo: string, number: number) => Promise<string>;
}

const wailsReviewsWrite = wailsReviews as unknown as ReviewsWriteBindings;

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
      () => ['github', 'gitlab'],
    ),
  getPullRequestDiff: (accountId: string, repo: string, num: number) =>
    invoke<DiffFile[]>('ReviewsAPI', 'GetPullRequestDiff', () => wailsReviews.GetPullRequestDiff(accountId, repo, num)),
  getReviewCapabilities: (accountId: string) =>
    invoke<ReviewCapabilities>(
      'ReviewsAPI',
      'GetReviewCapabilities',
      () => wailsReviewsWrite.GetReviewCapabilities(accountId),
      () => ({
        canApprove: false,
        canRequestChanges: false,
        canComment: false,
        canMerge: false,
        canViewCILogs: false,
        notes: 'Requires desktop runtime',
      }),
    ),
  approvePR: (accountId: string, repo: string, num: number, body = '') =>
    invoke<void>('ReviewsAPI', 'ApprovePR', () => wailsReviewsWrite.ApprovePR(accountId, repo, num, body)),
  requestChangesPR: (accountId: string, repo: string, num: number, body: string) =>
    invoke<void>('ReviewsAPI', 'RequestChangesPR', () =>
      wailsReviewsWrite.RequestChangesPR(accountId, repo, num, body),
    ),
  postPRComment: (accountId: string, repo: string, num: number, body: string) =>
    invoke<void>('ReviewsAPI', 'PostPRComment', () => wailsReviewsWrite.PostPRComment(accountId, repo, num, body)),
  mergePR: (accountId: string, repo: string, num: number, method: '' | 'merge' | 'squash' | 'rebase') =>
    invoke<void>('ReviewsAPI', 'MergePR', () => wailsReviewsWrite.MergePR(accountId, repo, num, method)),
  getPRChecksLogs: (accountId: string, repo: string, num: number) =>
    invoke<string>('ReviewsAPI', 'GetPRChecksLogs', () => wailsReviewsWrite.GetPRChecksLogs(accountId, repo, num)),
  checkoutBranch: (dir: string, branch: string) =>
    invoke<string>('ReviewsAPI', 'CheckoutBranch', () => wailsReviews.CheckoutBranch(dir, branch)),
};
