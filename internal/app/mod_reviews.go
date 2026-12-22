package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ReviewsModule owns GitHub/GitLab PR/MR accounts, review actions, CI logs, and branch checkout.
type ReviewsModule struct {
	mu     sync.RWMutex
	active bool
	deps   Deps
	api    *ReviewsAPI
}

// NewReviewsModule constructs the Reviews module.
func NewReviewsModule() *ReviewsModule {
	m := &ReviewsModule{}
	m.api = &ReviewsAPI{m: m}
	return m
}

func (m *ReviewsModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "reviews",
		Label:          "Reviews",
		Description:    "GitHub, GitLab, Bitbucket, Gitea, Forgejo, and Azure DevOps PR/MR inbox, threads, review actions, and CI logs",
		Icon:           "reviews",
		Order:          80,
		DefaultEnabled: true,
	}
}

func (m *ReviewsModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.active = true
	m.mu.Unlock()
	return nil
}

func (m *ReviewsModule) Close() error {
	m.mu.Lock()
	m.active = false
	m.mu.Unlock()
	return nil
}

func (m *ReviewsModule) Service() application.Service { return application.NewService(m.api) }

func (m *ReviewsModule) state() (Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.active {
		return Deps{}, moduleDisabledError("reviews")
	}
	return m.deps, nil
}

// ReviewsAPI exposes Git host PR/MR review RPC methods to Wails.
type ReviewsAPI struct {
	m *ReviewsModule
}

func (api *ReviewsAPI) ListGitAccounts() ([]store.GitAccount, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListGitAccounts()
}

func (api *ReviewsAPI) RegisteredGitProviders() []string {
	if _, err := api.m.state(); err != nil {
		return []string{}
	}
	return githost.RegisteredProviders()
}

func defaultAndValidateGitBaseURL(provider, baseURL string) (string, error) {
	if strings.TrimSpace(baseURL) == "" {
		switch strings.ToLower(strings.TrimSpace(provider)) {
		case "gitlab":
			baseURL = "https://gitlab.com"
		case "bitbucket":
			baseURL = "https://api.bitbucket.org/2.0"
		case "github", "":
			baseURL = "https://api.github.com"
		case "gitea", "forgejo", "azuredevops":
			return "", fmt.Errorf("base URL is required for %s accounts", provider)
		default:
			return "", fmt.Errorf("base URL is required for provider %q", provider)
		}
	}
	return githost.ValidateBaseURLForProvider(provider, baseURL)
}

func (api *ReviewsAPI) SaveGitAccount(acct store.GitAccount, pat string) (store.GitAccount, error) {
	deps, err := api.m.state()
	if err != nil {
		return store.GitAccount{}, err
	}
	var existingRef string
	if acct.ID == "" {
		ref, err := store.NewSecretRef("git")
		if err != nil {
			return store.GitAccount{}, err
		}
		acct.ID = ref
	} else if existing, ok, err := deps.DB.GetGitAccount(acct.ID); err != nil {
		return store.GitAccount{}, err
	} else if ok {
		existingRef = existing.SecretRef
	}
	acct.SecretRef = existingRef

	validBase, err := defaultAndValidateGitBaseURL(acct.Provider, acct.BaseURL)
	if err != nil {
		return store.GitAccount{}, err
	}
	acct.BaseURL = validBase

	createdSecret := false
	if strings.TrimSpace(pat) != "" {
		if acct.SecretRef == "" {
			ref, err := store.NewSecretRef("pat")
			if err != nil {
				return store.GitAccount{}, err
			}
			acct.SecretRef = ref
			createdSecret = true
		}
		if err := deps.Secrets.Set(acct.SecretRef, strings.TrimSpace(pat)); err != nil {
			return store.GitAccount{}, fmt.Errorf("save access token in OS keyring: %w", err)
		}
	}
	acct.Enabled = true
	if err := deps.DB.SaveGitAccount(acct); err != nil {
		if createdSecret {
			_ = deps.Secrets.Delete(acct.SecretRef)
		}
		return store.GitAccount{}, err
	}
	githost.EvictAccount(acct.ID)
	deps.Log("reviews", "ok", fmt.Sprintf("saved %s account %s (access token stored in OS keyring)", acct.Provider, acct.Label))
	return acct, nil
}

func (api *ReviewsAPI) DeleteGitAccount(id string) error {
	deps, err := api.m.state()
	if err != nil {
		return err
	}
	if g, ok, err := deps.DB.GetGitAccount(id); err == nil && ok && g.SecretRef != "" {
		_ = deps.Secrets.Delete(g.SecretRef)
	}
	deleteReviewsInboxCacheForAccount(deps, id)
	githost.EvictAccount(id)
	return deps.DB.DeleteGitAccount(id)
}

// GitAccountTestResult summarizes a live connectivity and scope check for a Git host account.
type GitAccountTestResult struct {
	OK        bool   `json:"ok"`
	Username  string `json:"username,omitempty"`
	OpenCount int    `json:"openCount"`
	Error     string `json:"error,omitempty"`
}

// TestGitAccount validates credentials and base URL connectivity and returns the authenticated username and open PR/MR count.
func (api *ReviewsAPI) TestGitAccount(acct store.GitAccount, pat string) (GitAccountTestResult, error) {
	deps, err := api.m.state()
	if err != nil {
		return GitAccountTestResult{}, err
	}
	acct.Provider = strings.ToLower(strings.TrimSpace(acct.Provider))
	validBase, err := defaultAndValidateGitBaseURL(acct.Provider, acct.BaseURL)
	if err != nil {
		return GitAccountTestResult{OK: false, Error: err.Error()}, nil
	}
	acct.BaseURL = validBase

	token := strings.TrimSpace(pat)
	if token == "" && strings.TrimSpace(acct.ID) != "" {
		existing, ok, gerr := deps.DB.GetGitAccount(acct.ID)
		if gerr != nil {
			return GitAccountTestResult{}, gerr
		}
		if !ok {
			return GitAccountTestResult{OK: false, Error: fmt.Sprintf("git account %q not found", acct.ID)}, nil
		}
		if existing.SecretRef != "" {
			stored, serr := deps.Secrets.Get(existing.SecretRef)
			if serr == nil {
				token = strings.TrimSpace(stored)
			}
		}
	}
	if token == "" {
		return GitAccountTestResult{OK: false, Error: "Access token is missing — enter an access token to test."}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res := githost.TestAccount(ctx, acct, token)
	return GitAccountTestResult{
		OK:        res.OK,
		Username:  res.Username,
		OpenCount: res.OpenCount,
		Error:     res.Error,
	}, nil
}

// PullRequestBatch returns PR/MR results alongside per-account fetch errors.
type PullRequestBatch struct {
	Items  []githost.PullRequest `json:"items"`
	Errors []string              `json:"errors,omitempty"`
	Page   int                   `json:"page"`
}

func (api *ReviewsAPI) ListPullRequests(scope string) ([]githost.PullRequest, error) {
	batch, err := api.ListPullRequestsDetailed(scope, 1)
	if err != nil {
		return nil, err
	}
	if len(batch.Items) == 0 && len(batch.Errors) > 0 {
		return nil, fmt.Errorf("%s", batch.Errors[0])
	}
	return batch.Items, nil
}

func (api *ReviewsAPI) ListPullRequestsDetailed(scope string, page int) (PullRequestBatch, error) {
	deps, err := api.m.state()
	if err != nil {
		return PullRequestBatch{}, err
	}
	if page < 1 {
		page = 1
	}
	accts, err := deps.DB.ListGitAccounts()
	if err != nil {
		return PullRequestBatch{}, err
	}
	enabled := make([]store.GitAccount, 0, len(accts))
	for _, acct := range accts {
		if acct.Enabled {
			enabled = append(enabled, acct)
		}
	}
	if len(enabled) == 0 {
		return PullRequestBatch{Items: []githost.PullRequest{}, Page: page}, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	type acctResult struct {
		prs []githost.PullRequest
		err string
	}
	results := make([]acctResult, len(enabled))
	var wg sync.WaitGroup
	wg.Add(len(enabled))
	for i, acct := range enabled {
		go func(idx int, a store.GitAccount) {
			defer wg.Done()
			tok, gerr := deps.Secrets.Get(a.SecretRef)
			if gerr != nil || tok == "" {
				results[idx].err = fmt.Sprintf("%s: access token missing", a.Label)
				return
			}
			prs, lerr := githost.ListPullRequestsPage(ctx, a, tok, scope, page)
			if lerr != nil {
				results[idx].err = fmt.Sprintf("%s: %v", a.Label, lerr)
				return
			}
			results[idx].prs = prs
			if page == 1 {
				upsertReviewsInboxCache(deps, a.ID, scope, prs)
			}
		}(i, acct)
	}
	wg.Wait()

	out := make([]githost.PullRequest, 0)
	errs := make([]string, 0)
	for _, r := range results {
		if r.err != "" {
			errs = append(errs, r.err)
		}
		out = append(out, r.prs...)
	}
	return PullRequestBatch{Items: out, Errors: errs, Page: page}, nil
}

func (api *ReviewsAPI) GetPullRequestDiff(accountID, repo string, number int) ([]githost.DiffFile, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	acct, ok, err := deps.DB.GetGitAccount(accountID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("git account %q not found", accountID)
	}
	tok, err := deps.Secrets.Get(acct.SecretRef)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return githost.GetPullRequestDiff(ctx, acct, tok, repo, number)
}

func (api *ReviewsAPI) resolveAccountAndToken(accountID, repo string, number int) (Deps, store.GitAccount, string, error) {
	deps, err := api.m.state()
	if err != nil {
		return Deps{}, store.GitAccount{}, "", err
	}
	cleanID := strings.TrimSpace(accountID)
	if cleanID == "" {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("accountID is required")
	}
	cleanRepo := strings.TrimSpace(repo)
	if cleanRepo == "" {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("repository is required")
	}
	if number <= 0 {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("PR/MR number must be positive (got %d)", number)
	}
	acct, ok, err := deps.DB.GetGitAccount(cleanID)
	if err != nil {
		return Deps{}, store.GitAccount{}, "", err
	}
	if !ok {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("git account %q not found", cleanID)
	}
	tok, err := deps.Secrets.Get(acct.SecretRef)
	if err != nil {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("load access token from OS keyring: %w", err)
	}
	if strings.TrimSpace(tok) == "" {
		return Deps{}, store.GitAccount{}, "", fmt.Errorf("access token missing for git account %q", acct.Label)
	}
	return deps, acct, tok, nil
}

// GetReviewCapabilities reports which interactive review actions are supported for accountID.
func (api *ReviewsAPI) GetReviewCapabilities(accountID string) (githost.ReviewCapabilities, error) {
	deps, err := api.m.state()
	if err != nil {
		return githost.ReviewCapabilities{}, err
	}
	cleanID := strings.TrimSpace(accountID)
	if cleanID == "" {
		return githost.ReviewCapabilities{}, fmt.Errorf("accountID is required")
	}
	acct, ok, err := deps.DB.GetGitAccount(cleanID)
	if err != nil {
		return githost.ReviewCapabilities{}, err
	}
	if !ok {
		return githost.ReviewCapabilities{}, fmt.Errorf("git account %q not found", cleanID)
	}
	return githost.GetReviewCapabilities(acct), nil
}

// ApprovePR approves a pull/merge request and evicts the account's ETag cache.
func (api *ReviewsAPI) ApprovePR(accountID, repo string, number int, body string) error {
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := githost.ApprovePR(ctx, acct, tok, strings.TrimSpace(repo), number, body); err != nil {
		return err
	}
	deps.Log("reviews", "ok", fmt.Sprintf("approved %s#%d via %s", strings.TrimSpace(repo), number, acct.Label))
	return nil
}

// RequestChangesPR requests changes on a pull/merge request (or posts a prefixed note on GitLab CE)
// and evicts the account's ETag cache.
func (api *ReviewsAPI) RequestChangesPR(accountID, repo string, number int, body string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("a comment is required to request changes")
	}
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := githost.RequestChangesPR(ctx, acct, tok, strings.TrimSpace(repo), number, body); err != nil {
		return err
	}
	deps.Log("reviews", "ok", fmt.Sprintf("requested changes on %s#%d via %s", strings.TrimSpace(repo), number, acct.Label))
	return nil
}

// PostPRComment posts a comment on a pull/merge request and evicts the account's ETag cache.
func (api *ReviewsAPI) PostPRComment(accountID, repo string, number int, body string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := githost.PostPRComment(ctx, acct, tok, strings.TrimSpace(repo), number, body); err != nil {
		return err
	}
	deps.Log("reviews", "ok", fmt.Sprintf("posted comment on %s#%d via %s", strings.TrimSpace(repo), number, acct.Label))
	return nil
}

// MergePR merges a pull/merge request with method ("", "merge", "squash", "rebase")
// and evicts the account's ETag cache.
func (api *ReviewsAPI) MergePR(accountID, repo string, number int, method string) error {
	cleanMethod := strings.ToLower(strings.TrimSpace(method))
	switch cleanMethod {
	case "", "merge", "squash", "rebase":
	default:
		return fmt.Errorf("unsupported merge method %q (allowed: merge, squash, rebase)", method)
	}
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := githost.MergePR(ctx, acct, tok, strings.TrimSpace(repo), number, cleanMethod); err != nil {
		return err
	}
	labelMethod := cleanMethod
	if labelMethod == "" {
		labelMethod = "default"
	}
	deps.Log("reviews", "ok", fmt.Sprintf("merged %s#%d (%s) via %s", strings.TrimSpace(repo), number, labelMethod, acct.Label))
	return nil
}

// GetPRChecksLogs fetches bounded (<= 1 MiB) CI check-run or pipeline job logs for a pull/merge request.
func (api *ReviewsAPI) GetPRChecksLogs(accountID, repo string, number int) (string, error) {
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	logs, err := githost.GetPRChecksLogs(ctx, acct, tok, strings.TrimSpace(repo), number)
	if err != nil {
		return "", err
	}
	deps.Log("reviews", "ok", fmt.Sprintf("loaded CI logs for %s#%d (%d bytes)", strings.TrimSpace(repo), number, len(logs)))
	return logs, nil
}

// GetPullRequestThread fetches the PR/MR description, conversation comments, and inline diff comments.
func (api *ReviewsAPI) GetPullRequestThread(accountID, repo string, number int) (githost.PullRequestThread, error) {
	_, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return githost.PullRequestThread{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return githost.GetPullRequestThread(ctx, acct, tok, strings.TrimSpace(repo), number)
}

// PostInlineReviewComment posts a line-anchored inline review comment on a PR/MR diff.
func (api *ReviewsAPI) PostInlineReviewComment(accountID, repo string, number int, path string, line int, side, body string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("comment body cannot be empty")
	}
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := githost.PostInlineReviewComment(ctx, acct, tok, strings.TrimSpace(repo), number, path, line, side, body); err != nil {
		return err
	}
	deps.Log("reviews", "ok", fmt.Sprintf("posted inline comment on %s#%d (%s:%d)", strings.TrimSpace(repo), number, strings.TrimSpace(path), line))
	return nil
}

// CheckoutBranch fetches branch from origin and switches a local site directory onto it.
func (api *ReviewsAPI) CheckoutBranch(projectDir, branch string) (string, error) {
	deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cleanDir, err := validateDirInRoots(projectDir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.FetchAndCheckout(cleanDir, branch)
}

func matchingWWWRootFor(cleanDir string, roots []string) string {
	for _, r := range roots {
		if strings.TrimSpace(r) == "" {
			continue
		}
		if _, err := validateDirInRoots(cleanDir, []string{r}); err == nil {
			if abs, aerr := filepath.Abs(strings.TrimSpace(r)); aerr == nil {
				return abs
			}
			return strings.TrimSpace(r)
		}
	}
	return filepath.Dir(cleanDir)
}

// CheckoutBranchWorktree creates a disposable sibling Git worktree on branch inside the matching
// wwwRoot so dirty main repositories remain untouched during PR review.
func (api *ReviewsAPI) CheckoutBranchWorktree(projectDir, branch string) (string, error) {
	deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	roots := deps.Config().WWWRoots
	cleanDir, err := validateDirInRoots(projectDir, roots)
	if err != nil {
		return "", err
	}
	root := matchingWWWRootFor(cleanDir, roots)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	wtPath, err := gitlocal.CheckoutBranchWorktree(ctx, cleanDir, branch, root)
	if err != nil {
		return "", err
	}
	if deps.Log != nil {
		deps.Log("reviews", "ok", fmt.Sprintf("checked out %s in new worktree %s", strings.TrimSpace(branch), wtPath))
	}
	return wtPath, nil
}

// ListReviewWorktrees returns linked Git worktrees registered under projectDir.
func (api *ReviewsAPI) ListReviewWorktrees(projectDir string) ([]gitlocal.WorktreeInfo, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	cleanDir, err := validateDirInRoots(projectDir, deps.Config().WWWRoots)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return gitlocal.ListWorktrees(ctx, cleanDir)
}

// RemoveReviewWorktree safely removes a linked review worktree (refusing the main worktree).
func (api *ReviewsAPI) RemoveReviewWorktree(projectDir, worktreePath string, force bool) error {
	deps, err := api.m.state()
	if err != nil {
		return err
	}
	roots := deps.Config().WWWRoots
	cleanRepo, err := validateDirInRoots(projectDir, roots)
	if err != nil {
		return err
	}
	cleanWT, err := validateDirInRoots(worktreePath, roots)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := gitlocal.RemoveWorktree(ctx, cleanRepo, cleanWT, force); err != nil {
		return err
	}
	if deps.Log != nil {
		deps.Log("reviews", "ok", fmt.Sprintf("removed review worktree %s", cleanWT))
	}
	return nil
}
