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

// GetPRChecks returns structured CI check-runs (or pipeline jobs) and file+line annotations
// for the pull/merge request head commit.
func (api *ReviewsAPI) GetPRChecks(accountID, repo string, number int) (githost.PRChecksSummary, error) {
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return githost.PRChecksSummary{}, err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 25*time.Second)
	defer cancel()
	summary, err := githost.ListPRCheckRuns(ctx, acct, tok, strings.TrimSpace(repo), number)
	if err != nil {
		return githost.PRChecksSummary{}, err
	}
	if deps.Log != nil {
		deps.Log("reviews", "ok", fmt.Sprintf("loaded %d CI check(s) for %s#%d (%s)", summary.TotalCount, strings.TrimSpace(repo), number, summary.Status))
	}
	return summary, nil
}

// SetPRThreadResolved resolves or unresolves an inline review thread on providers supporting it.
func (api *ReviewsAPI) SetPRThreadResolved(accountID, repo string, number int, threadID string, resolved bool) error {
	cleanThread := strings.TrimSpace(threadID)
	if cleanThread == "" {
		return fmt.Errorf("thread ID is required")
	}
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 20*time.Second)
	defer cancel()
	if err := githost.SetReviewThreadResolved(ctx, acct, tok, strings.TrimSpace(repo), number, cleanThread, resolved); err != nil {
		return err
	}
	state := "unresolved"
	if resolved {
		state = "resolved"
	}
	if deps.Log != nil {
		deps.Log("reviews", "ok", fmt.Sprintf("marked thread %s %s on %s#%d", cleanThread, state, strings.TrimSpace(repo), number))
	}
	return nil
}

// SubmitDraftReview submits a batched PR/MR review containing optional summary text, event
// (COMMENT, APPROVE, REQUEST_CHANGES), and queued inline comments in a single request where supported.
func (api *ReviewsAPI) SubmitDraftReview(accountID, repo string, number int, req githost.DraftReviewRequest) error {
	deps, acct, tok, err := api.resolveAccountAndToken(accountID, repo, number)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(nonNilContext(deps.StopCtx), 25*time.Second)
	defer cancel()
	if err := githost.SubmitBatchReview(ctx, acct, tok, strings.TrimSpace(repo), number, req); err != nil {
		return err
	}
	if deps.Log != nil {
		event := strings.ToUpper(strings.TrimSpace(req.Event))
		if event == "" {
			event = "COMMENT"
		}
		deps.Log("reviews", "ok", fmt.Sprintf("submitted %s review on %s#%d (%d inline comment(s))", event, strings.TrimSpace(repo), number, len(req.Comments)))
	}
	return nil
}

// GetPRWorktreeStack looks up an active ephemeral WorktreeStack matching siteDomain and branch
// (or slug) so Reviews can badge and link directly to the running preview environment.
func (api *ReviewsAPI) GetPRWorktreeStack(siteDomain, branch string) (*store.WorktreeStack, error) {
	deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil {
		return nil, nil
	}
	domain := strings.ToLower(strings.TrimSpace(siteDomain))
	br := strings.TrimSpace(branch)
	if domain == "" || br == "" {
		return nil, nil
	}
	if st, ok, gerr := deps.DB.GetWorktreeStackBySiteAndBranch(domain, br); gerr != nil {
		return nil, gerr
	} else if ok {
		return &st, nil
	}
	slug := worktreeSlug(br)
	if st, ok, gerr := deps.DB.GetWorktreeStackBySiteAndBranch(domain, slug); gerr != nil {
		return nil, gerr
	} else if ok {
		return &st, nil
	}
	return nil, nil
}

// checkoutBranchWorktreeShared reconciles worktree checkout creation between ReviewsAPI and
// SitesAPI so both flows invoke gitlocal.CheckoutBranchWorktree through one shared path.
func checkoutBranchWorktreeShared(ctx context.Context, deps Deps, logScope, repoDir, branch, rootDir string) (string, error) {
	wtPath, err := gitlocal.CheckoutBranchWorktree(ctx, repoDir, branch, rootDir)
	if err != nil {
		return "", err
	}
	if deps.Log != nil && logScope != "" {
		deps.Log(logScope, "ok", fmt.Sprintf("checked out %s in new worktree %s", strings.TrimSpace(branch), wtPath))
	}
	return wtPath, nil
}
