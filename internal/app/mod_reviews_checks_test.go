package app

import (
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func TestReviewsGetPRWorktreeStackAndValidation(t *testing.T) {
	a, _ := newTestApp(t)
	rm := testMod[*ReviewsModule](t, a, "reviews")

	if err := a.db.SaveWorktreeStack(store.WorktreeStack{
		ID:           "wt-pr-9",
		SiteID:       "site-web",
		SiteDomain:   "web.test",
		RepoPath:     t.TempDir(),
		Branch:       "feat/pr-9",
		Slug:         "feat-pr-9",
		WorktreePath: t.TempDir(),
		Domain:       "feat-pr-9.web.test",
		Status:       "active",
	}); err != nil {
		t.Fatalf("SaveWorktreeStack: %v", err)
	}

	st, err := rm.api.GetPRWorktreeStack("web.test", "feat/pr-9")
	if err != nil || st == nil || st.Domain != "feat-pr-9.web.test" {
		t.Fatalf("expected active worktree stack, got st=%+v err=%v", st, err)
	}
	missing, err := rm.api.GetPRWorktreeStack("web.test", "no-such-branch")
	if err != nil || missing != nil {
		t.Fatalf("expected nil stack for missing branch, got st=%+v err=%v", missing, err)
	}
	if err := rm.api.SetPRThreadResolved("acct-1", "acme/web", 1, "", true); err == nil {
		t.Fatal("expected empty threadID rejected")
	}
}
