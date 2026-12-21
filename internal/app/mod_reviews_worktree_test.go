package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func runGitTestCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestReviewsCheckoutBranchWorktreeDirtyRepoAndCleanup(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not available")
	}

	wwwRoot := t.TempDir()
	repoDir := filepath.Join(wwwRoot, "demo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runGitTestCmd(t, repoDir, "init", "-b", "main")
	runGitTestCmd(t, repoDir, "config", "user.email", "dev0-test@example.com")
	runGitTestCmd(t, repoDir, "config", "user.name", "dev0 Test")

	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repoDir, "add", "app.txt")
	runGitTestCmd(t, repoDir, "commit", "-m", "initial")

	// Create PR branch with a different commit, then return to main and leave dirty changes.
	runGitTestCmd(t, repoDir, "checkout", "-b", "feat/pr-42")
	if err := os.WriteFile(filepath.Join(repoDir, "pr.txt"), []byte("pr change\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitTestCmd(t, repoDir, "add", "pr.txt")
	runGitTestCmd(t, repoDir, "commit", "-m", "pr commit")
	runGitTestCmd(t, repoDir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "app.txt"), []byte("dirty local work\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mod := NewReviewsModule()
	if err := mod.Init(Deps{
		Config: func() config.Config { return config.Config{WWWRoots: []string{wwwRoot}} },
		Log:    func(_, _, _ string) {},
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mod.Close() })

	wtPath, err := mod.api.CheckoutBranchWorktree(repoDir, "feat/pr-42")
	if err != nil {
		t.Fatalf("CheckoutBranchWorktree failed: %v", err)
	}
	if !strings.HasPrefix(wtPath, wwwRoot) {
		t.Fatalf("expected worktree inside wwwRoot %q, got %q", wwwRoot, wtPath)
	}
	if _, err := os.Stat(filepath.Join(wtPath, "pr.txt")); err != nil {
		t.Fatalf("expected pr.txt in new worktree: %v", err)
	}
	// Main repo dirty file must remain untouched.
	mainBytes, err := os.ReadFile(filepath.Join(repoDir, "app.txt"))
	if err != nil || string(mainBytes) != "dirty local work\n" {
		t.Fatalf("expected dirty main worktree preserved, got %q err=%v", string(mainBytes), err)
	}

	wts, err := mod.api.ListReviewWorktrees(repoDir)
	if err != nil || len(wts) < 2 {
		t.Fatalf("expected at least 2 worktrees, got %+v err=%v", wts, err)
	}

	// Refuses to remove main worktree.
	if err := mod.api.RemoveReviewWorktree(repoDir, repoDir, true); err == nil {
		t.Fatal("expected RemoveReviewWorktree to refuse removing main worktree")
	}

	// Removes linked review worktree cleanly.
	if err := mod.api.RemoveReviewWorktree(repoDir, wtPath, false); err != nil {
		t.Fatalf("RemoveReviewWorktree failed: %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Fatalf("expected worktree directory removed, stat err=%v", err)
	}
}
