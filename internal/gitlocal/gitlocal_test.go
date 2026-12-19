package gitlocal

import (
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
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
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
