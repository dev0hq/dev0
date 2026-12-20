package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/store"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// ReviewsModule owns read-only GitHub/GitLab PR/MR accounts and branch checkout.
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
		Description:    "Read-only GitHub and GitLab PR/MR inbox via PAT in Credential Manager",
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

	if strings.TrimSpace(acct.BaseURL) == "" {
		if strings.EqualFold(acct.Provider, "gitlab") {
			acct.BaseURL = "https://gitlab.com"
		} else {
			acct.BaseURL = "https://api.github.com"
		}
	}
	validBase, err := githost.ValidateBaseURL(acct.BaseURL)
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
			return store.GitAccount{}, fmt.Errorf("save PAT in Credential Manager: %w", err)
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
	deps.Log("reviews", "ok", fmt.Sprintf("saved %s account %s (PAT stored in Credential Manager)", acct.Provider, acct.Label))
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
	githost.EvictAccount(id)
	return deps.DB.DeleteGitAccount(id)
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
				results[idx].err = fmt.Sprintf("%s: PAT missing", a.Label)
				return
			}
			prs, lerr := githost.ListPullRequestsPage(ctx, a, tok, scope, page)
			if lerr != nil {
				results[idx].err = fmt.Sprintf("%s: %v", a.Label, lerr)
				return
			}
			results[idx].prs = prs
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
