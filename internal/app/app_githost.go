package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/githost"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/store"
)

func (a *App) ListGitAccounts() ([]store.GitAccount, error) { return a.db.ListGitAccounts() }
func (a *App) RegisteredGitProviders() []string            { return githost.RegisteredProviders() }

func (a *App) SaveGitAccount(acct store.GitAccount, pat string) (store.GitAccount, error) {
	var existingRef string
	if acct.ID == "" {
		ref, err := store.NewSecretRef("git")
		if err != nil {
			return store.GitAccount{}, err
		}
		acct.ID = ref
	} else if existing, ok, err := a.db.GetGitAccount(acct.ID); err != nil {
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
		if err := a.secrets.Set(acct.SecretRef, strings.TrimSpace(pat)); err != nil {
			return store.GitAccount{}, fmt.Errorf("save PAT in Credential Manager: %w", err)
		}
	}
	acct.Enabled = true
	if err := a.db.SaveGitAccount(acct); err != nil {
		if createdSecret {
			_ = a.secrets.Delete(acct.SecretRef)
		}
		return store.GitAccount{}, err
	}
	githost.EvictAccount(acct.ID)
	a.logBuf.Append("reviews", "ok", fmt.Sprintf("saved %s account %s (PAT stored in Credential Manager)", acct.Provider, acct.Label))
	return acct, nil
}

func (a *App) DeleteGitAccount(id string) error {
	list, _ := a.db.ListGitAccounts()
	for _, g := range list {
		if g.ID == id && g.SecretRef != "" {
			_ = a.secrets.Delete(g.SecretRef)
		}
	}
	githost.EvictAccount(id)
	return a.db.DeleteGitAccount(id)
}

func (a *App) ListPullRequests(scope string) ([]githost.PullRequest, error) {
	accts, err := a.db.ListGitAccounts()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out := make([]githost.PullRequest, 0)
	var firstErr error
	for _, acct := range accts {
		if !acct.Enabled {
			continue
		}
		tok, err := a.secrets.Get(acct.SecretRef)
		if err != nil || tok == "" {
			if firstErr == nil {
				firstErr = fmt.Errorf("PAT missing for %s", acct.Label)
			}
			continue
		}
		prs, err := githost.ListPullRequests(ctx, acct, tok, scope)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, prs...)
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return out, nil
}

func (a *App) GetPullRequestDiff(accountID, repo string, number int) ([]githost.DiffFile, error) {
	accts, err := a.db.ListGitAccounts()
	if err != nil {
		return nil, err
	}
	for _, acct := range accts {
		if acct.ID == accountID {
			tok, err := a.secrets.Get(acct.SecretRef)
			if err != nil {
				return nil, err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			return githost.GetPullRequestDiff(ctx, acct, tok, repo, number)
		}
	}
	return nil, fmt.Errorf("git account %q not found", accountID)
}

// CheckoutBranch fetches branch from origin and switches a local site directory onto it.
func (a *App) CheckoutBranch(projectDir, branch string) (string, error) {
	cleanDir, err := validateDirInRoots(projectDir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.FetchAndCheckout(cleanDir, branch)
}
