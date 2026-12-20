import * as wailsReviews from '../../../bindings/github.com/dev0hq/dev0/internal/app/reviewsapi';
import type * as wstore from '../../../bindings/github.com/dev0hq/dev0/internal/store/models';
import { invoke } from '../../lib/invoke';
import type { DiffFile, GitAccount, PullRequest, PullRequestBatch } from '../../lib/types';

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
  checkoutBranch: (dir: string, branch: string) =>
    invoke<string>('ReviewsAPI', 'CheckoutBranch', () => wailsReviews.CheckoutBranch(dir, branch)),
};
