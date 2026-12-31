package gitlocal

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsBranchAlreadyExists(t *testing.T) {
	if !isBranchAlreadyExists("fatal: a branch named 'feat/x' already exists") {
		t.Fatal("expected match for existing branch error")
	}
	if isBranchAlreadyExists("fatal: permission denied") {
		t.Fatal("unexpected match for unrelated git error")
	}
	if isBranchAlreadyExists("fatal: '/tmp/foo' already exists") {
		t.Fatal("unexpected match for directory collision without branch")
	}
}

func TestValidateDirAndBranchRejectFlags(t *testing.T) {
	if _, err := validateDir("-c"); err == nil {
		t.Fatal("expected flag-like dir rejection")
	}
	if _, err := validateDir("bad\npath"); err == nil {
		t.Fatal("expected newline dir rejection")
	}
	dir := t.TempDir()
	if _, err := validateBranch(dir, "--upload-pack=evil"); err == nil {
		t.Fatal("expected flag-like branch rejection")
	}
	if _, err := Checkout(dir, "-b"); err == nil {
		t.Fatal("expected Checkout to reject flag-like branch")
	}
	if _, err := FetchAndCheckout(dir, "-b"); err == nil {
		t.Fatal("expected FetchAndCheckout to reject flag-like branch")
	}
}

func TestInspectAndListBranchesOnTempRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		full := append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=", "-c", "core.fsmonitor=false", "-C", dir}, args...)
		cmd := exec.Command("git", full...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, out, err)
		}
	}
	run("init", "-b", "main")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")

	st := Inspect(dir)
	if !st.IsRepo || st.Branch != "main" || st.Dirty != 0 {
		t.Fatalf("unexpected git status: %+v", st)
	}
	branches, err := ListBranches(dir)
	if err != nil || len(branches) != 1 || branches[0] != "main" {
		t.Fatalf("unexpected branches: %v err=%v", branches, err)
	}
	out, err := Checkout(dir, "main")
	if err != nil {
		t.Fatalf("Checkout main failed: %s (%v)", out, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "dirty.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	diff, err := Diff(dir)
	if err != nil || !strings.Contains(diff, "dirty.txt") {
		t.Fatalf("expected dirty.txt in diff fallback, got %q err=%v", diff, err)
	}
	if _, err := AddWorktree(dir, "--orphan", t.TempDir()); err == nil {
		t.Fatal("expected leading-dash branch rejection in AddWorktree")
	}
	wwwRoot := t.TempDir()
	wt, err := AddWorktree(dir, "wt-branch", wwwRoot)
	if err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Fatalf("expected worktree dir %q: %v", wt, err)
	}
}

func TestReadOriginURLFromConfig(t *testing.T) {
	writeCfg := func(t *testing.T, body string) string {
		t.Helper()
		gitDir := filepath.Join(t.TempDir(), ".git")
		if err := os.MkdirAll(gitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return gitDir
	}

	g1 := writeCfg(t, "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = https://github.com/dev0hq/dev0.git # comment\n")
	if url, ok := readOriginURLFromConfig(g1, true); !ok || url != "https://github.com/dev0hq/dev0.git" {
		t.Fatalf("unexpected origin url: %q ok=%v", url, ok)
	}
	// Worktree (.git is a file) falls back.
	if _, ok := readOriginURLFromConfig(g1, false); ok {
		t.Fatal("expected worktree fallback when isDir=false")
	}
	// includeIf falls back.
	g2 := writeCfg(t, "[remote \"origin\"]\n\turl = https://example.com/a.git\n[includeIf \"gitdir:~/work/\"]\n\tpath = ~/.gitconfig-work\n")
	if _, ok := readOriginURLFromConfig(g2, true); ok {
		t.Fatal("expected includeIf config to fall back")
	}
	// url insteadOf section falls back.
	g3 := writeCfg(t, "[url \"ssh://git@github.com/\"]\n\tinsteadOf = https://github.com/\n[remote \"origin\"]\n\turl = https://github.com/a/b.git\n")
	if _, ok := readOriginURLFromConfig(g3, true); ok {
		t.Fatal("expected url rewrite config to fall back")
	}
	// Missing origin falls back.
	g4 := writeCfg(t, "[core]\n\tbare = false\n")
	if _, ok := readOriginURLFromConfig(g4, true); ok {
		t.Fatal("expected missing origin to fall back")
	}
}

func TestWriteOpsAndWorktreesOnTempRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	bareDir := t.TempDir()
	runAt := func(dir string, args ...string) string {
		t.Helper()
		full := append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=", "-c", "core.fsmonitor=false", "-C", dir}, args...)
		cmd := exec.Command("git", full...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git -C %s %v failed: %s (%v)", dir, args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	runAt(bareDir, "init", "--bare", "-b", "main")

	repoDir := t.TempDir()
	runAt(repoDir, "init", "-b", "main")
	runAt(repoDir, "config", "user.email", "test@example.com")
	runAt(repoDir, "config", "user.name", "Test User")
	runAt(repoDir, "remote", "add", "origin", bareDir)

	// Stage and unstage before first commit (unborn HEAD).
	firstPath := filepath.Join(repoDir, "first.txt")
	if err := os.WriteFile(firstPath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StageFiles(ctx, repoDir, []string{"first.txt"}); err != nil {
		t.Fatalf("StageFiles (unborn) failed: %v", err)
	}
	if err := UnstageFiles(ctx, repoDir, []string{"first.txt"}); err != nil {
		t.Fatalf("UnstageFiles (unborn) failed: %v", err)
	}
	if st := runAt(repoDir, "status", "--porcelain"); !strings.HasPrefix(st, "??") {
		t.Fatalf("expected untracked file after unborn unstage, got %q", st)
	}

	// Stage, commit (even message starting with --), verify hash.
	if err := StageFiles(ctx, repoDir, []string{"first.txt"}); err != nil {
		t.Fatalf("StageFiles failed: %v", err)
	}
	hash, err := Commit(ctx, repoDir, "--initial commit")
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if len(hash) < 40 {
		t.Fatalf("expected full commit hash, got %q", hash)
	}
	if got := runAt(repoDir, "log", "-1", "--format=%s"); got != "--initial commit" {
		t.Fatalf("expected literal commit message, got %q", got)
	}

	// Unstage after commit.
	secondPath := filepath.Join(repoDir, "second.txt")
	if err := os.WriteFile(secondPath, []byte("world"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StageFiles(ctx, repoDir, []string{"second.txt"}); err != nil {
		t.Fatalf("StageFiles second failed: %v", err)
	}
	if err := UnstageFiles(ctx, repoDir, []string{"second.txt"}); err != nil {
		t.Fatalf("UnstageFiles second failed: %v", err)
	}
	if st := runAt(repoDir, "status", "--porcelain"); !strings.Contains(st, "?? second.txt") {
		t.Fatalf("expected untracked second.txt after unstage, got %q", st)
	}

	// Push with upstream and Fetch.
	if err := Push(ctx, repoDir, "origin", "main", true); err != nil {
		t.Fatalf("Push failed: %v", err)
	}
	if err := Fetch(ctx, repoDir, "origin"); err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}

	// Branch deletion guards & force delete.
	if err := DeleteBranch(ctx, repoDir, "HEAD", true); err == nil {
		t.Fatal("expected DeleteBranch to refuse HEAD")
	}
	if err := DeleteBranch(ctx, repoDir, "main", true); err == nil {
		t.Fatal("expected DeleteBranch to refuse checked-out branch")
	}
	runAt(repoDir, "checkout", "-b", "feat/temp")
	if err := os.WriteFile(filepath.Join(repoDir, "feat.txt"), []byte("f"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StageFiles(ctx, repoDir, []string{"feat.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Commit(ctx, repoDir, "feat commit"); err != nil {
		t.Fatal(err)
	}
	runAt(repoDir, "checkout", "main")
	if err := DeleteBranch(ctx, repoDir, "feat/temp", false); err == nil {
		t.Fatal("expected non-force delete of unmerged branch to fail")
	}
	if err := DeleteBranch(ctx, repoDir, "feat/temp", true); err != nil {
		t.Fatalf("force DeleteBranch failed: %v", err)
	}

	// Worktrees list & remove.
	wwwRoot := t.TempDir()
	wtPath, err := AddWorktree(repoDir, "wt-ops", wwwRoot)
	if err != nil {
		t.Fatalf("AddWorktree failed: %v", err)
	}
	wts, err := ListWorktrees(ctx, repoDir)
	if err != nil {
		t.Fatalf("ListWorktrees failed: %v", err)
	}
	if len(wts) != 2 || !wts[0].IsMain || wts[1].IsMain || wts[1].Branch != "wt-ops" {
		t.Fatalf("unexpected worktrees: %+v", wts)
	}
	if err := RemoveWorktree(ctx, repoDir, repoDir, true); err == nil {
		t.Fatal("expected RemoveWorktree to refuse main worktree")
	}
	if err := RemoveWorktree(ctx, repoDir, t.TempDir(), false); err == nil {
		t.Fatal("expected RemoveWorktree to refuse unregistered dir")
	}
	if err := RemoveWorktree(ctx, repoDir, wtPath, false); err != nil {
		t.Fatalf("RemoveWorktree failed: %v", err)
	}
	wtsAfter, err := ListWorktrees(ctx, repoDir)
	if err != nil || len(wtsAfter) != 1 {
		t.Fatalf("expected 1 worktree after removal, got %+v err=%v", wtsAfter, err)
	}
}

func TestWriteOpsRejectUnsafeInputs(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := StageFiles(ctx, dir, nil); err == nil {
		t.Fatal("expected empty paths rejection")
	}
	for _, bad := range []string{"", "--all", "../escape", "/etc/passwd", "a\nb"} {
		if err := StageFiles(ctx, dir, []string{bad}); err == nil {
			t.Errorf("StageFiles accepted unsafe path %q", bad)
		}
		if err := UnstageFiles(ctx, dir, []string{bad}); err == nil {
			t.Errorf("UnstageFiles accepted unsafe path %q", bad)
		}
	}
	if _, err := Commit(ctx, dir, "   "); err == nil {
		t.Fatal("expected empty commit message rejection")
	}
	if _, err := Commit(ctx, dir, "bad\x00msg"); err == nil {
		t.Fatal("expected NUL commit message rejection")
	}
	for _, badRemote := range []string{"--exec=evil", "https://evil.test/repo.git", "bad remote"} {
		if err := Push(ctx, dir, badRemote, "", false); err == nil {
			t.Errorf("Push accepted unsafe remote %q", badRemote)
		}
		if err := Fetch(ctx, dir, badRemote); err == nil {
			t.Errorf("Fetch accepted unsafe remote %q", badRemote)
		}
	}
	for _, badBranch := range []string{"", "HEAD", "head", "@", "--delete"} {
		if err := DeleteBranch(ctx, dir, badBranch, false); err == nil {
			t.Errorf("DeleteBranch accepted unsafe branch %q", badBranch)
		}
	}
}

func TestParseWorktreesPorcelain(t *testing.T) {
	raw := strings.Join([]string{
		"worktree /repos/main",
		"HEAD 1111111111111111111111111111111111111111",
		"branch refs/heads/main",
		"",
		"worktree /repos/wt-det",
		"HEAD 2222222222222222222222222222222222222222",
		"detached",
		"locked reason here",
		"",
		"worktree /repos/wt-gone",
		"HEAD 3333333333333333333333333333333333333333",
		"branch refs/heads/feat/gone",
		"prunable gitdir file points to non-existent location",
		"",
	}, "\n")
	wts := parseWorktreesPorcelain(raw)
	if len(wts) != 3 {
		t.Fatalf("expected 3 worktrees, got %d: %+v", len(wts), wts)
	}
	if !wts[0].IsMain || wts[0].Branch != "main" {
		t.Fatalf("unexpected main worktree: %+v", wts[0])
	}
	if wts[1].IsMain || !wts[1].Detached || !wts[1].Locked {
		t.Fatalf("unexpected detached/locked worktree: %+v", wts[1])
	}
	if !wts[2].Prunable || wts[2].Branch != "feat/gone" {
		t.Fatalf("unexpected prunable worktree: %+v", wts[2])
	}
}
