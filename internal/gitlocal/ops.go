package gitlocal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// AddWorktree creates a sibling Git worktree on branch inside wwwRoot so it auto-appears as a .test site.
func AddWorktree(repoDir, branch, wwwRoot string) (string, error) {
	cleanRepo, err := validateDir(repoDir)
	if err != nil {
		return "", err
	}
	cleanRoot, err := validateDir(wwwRoot)
	if err != nil {
		return "", err
	}
	cleanBranch, err := validateBranch(cleanRepo, branch)
	if err != nil {
		return "", err
	}
	slug := sanitizeSlug(cleanBranch)
	target := filepath.Join(cleanRoot, filepath.Base(cleanRepo)+"-"+slug)
	if rel, err := filepath.Rel(cleanRoot, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("computed worktree path escapes wwwRoot")
	}
	if _, err := os.Stat(target); err == nil {
		return target, nil
	}
	args := make([]string, 0, len(safeGitConfigArgs)+8)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanRepo, "worktree", "add", "-b", cleanBranch, "--", target)
	out, truncated, err := runGit(gitLocalTimeout, maxGitMetaBytes, args...)
	if err != nil {
		msg1 := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if !isBranchAlreadyExists(msg1) {
			return "", &worktreeErr{msg: msg1}
		}
		retryArgs := make([]string, 0, len(safeGitConfigArgs)+7)
		retryArgs = append(retryArgs, safeGitConfigArgs...)
		retryArgs = append(retryArgs, "-C", cleanRepo, "worktree", "add", "--", target, cleanBranch)
		out2, trunc2, err2 := runGit(gitLocalTimeout, maxGitMetaBytes, retryArgs...)
		if err2 != nil {
			msg2 := strings.TrimSpace(formatOutput(out2, trunc2, "[output truncated]"))
			return "", &worktreeErr{msg: strings.TrimSpace(msg1 + "\n" + msg2)}
		}
	}
	Invalidate(cleanRepo)
	Invalidate(target)
	return target, nil
}

// CheckoutBranchWorktree fetches branch from origin when available and creates a sibling linked
// Git worktree inside wwwRoot without touching the main working tree (ideal for dirty repos).
func CheckoutBranchWorktree(ctx context.Context, repoDir, branch, wwwRoot string) (string, error) {
	cleanRepo, err := validateDir(repoDir)
	if err != nil {
		return "", err
	}
	cleanRoot, err := validateDir(wwwRoot)
	if err != nil {
		return "", err
	}
	cleanBranch, err := validateBranch(cleanRepo, branch)
	if err != nil {
		return "", err
	}

	// Best-effort fetch of the requested branch from origin; local-only repos continue smoothly.
	fetchArgs := make([]string, 0, len(safeGitConfigArgs)+7)
	fetchArgs = append(fetchArgs, safeGitConfigArgs...)
	fetchArgs = append(fetchArgs, "-C", cleanRepo, "fetch", "origin", "--", cleanBranch)
	_, _, _ = runGitCtx(ctx, gitPullTimeout, maxGitMetaBytes, "", fetchArgs...)

	slug := sanitizeSlug(cleanBranch)
	target := filepath.Join(cleanRoot, filepath.Base(cleanRepo)+"-"+slug)
	if rel, err := filepath.Rel(cleanRoot, target); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("computed worktree path escapes wwwRoot")
	}
	if _, err := os.Stat(target); err == nil {
		wts, lerr := ListWorktrees(ctx, cleanRepo)
		if lerr != nil {
			return "", fmt.Errorf("verify existing worktree %q: %w", target, lerr)
		}
		targetCanon := canonicalComparePath(target)
		for _, wt := range wts {
			if canonicalComparePath(wt.Path) == targetCanon {
				if wt.Branch != cleanBranch {
					return "", fmt.Errorf("existing worktree %q is on branch %q, expected %q", target, wt.Branch, cleanBranch)
				}
				return target, nil
			}
		}
		return "", fmt.Errorf("target path %q already exists and is not a registered worktree of %q", target, cleanRepo)
	}

	hasRef := func(ref string) bool {
		verifyArgs := make([]string, 0, len(readOnlyGitConfigArgs)+7)
		verifyArgs = append(verifyArgs, "--no-optional-locks")
		verifyArgs = append(verifyArgs, readOnlyGitConfigArgs...)
		verifyArgs = append(verifyArgs, "-C", cleanRepo, "show-ref", "--verify", "--quiet", ref)
		_, _, _, verr := runGitSplitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, verifyArgs...)
		return verr == nil
	}

	var args []string
	switch {
	case hasRef("refs/heads/" + cleanBranch):
		args = append(args, safeGitConfigArgs...)
		args = append(args, "-C", cleanRepo, "worktree", "add", "--", target, cleanBranch)
	case hasRef("refs/remotes/origin/" + cleanBranch):
		args = append(args, safeGitConfigArgs...)
		args = append(args, "-C", cleanRepo, "worktree", "add", "-b", cleanBranch, "--", target, "origin/"+cleanBranch)
	default:
		return AddWorktree(cleanRepo, cleanBranch, cleanRoot)
	}

	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, "", args...)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return "", fmt.Errorf("git worktree add failed: %s: %w", msg, err)
		}
		return "", fmt.Errorf("git worktree add failed: %w", err)
	}
	Invalidate(cleanRepo)
	Invalidate(target)
	return target, nil
}

func sanitizeSlug(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "site"
	}
	return res
}

func isBranchAlreadyExists(output string) bool {
	lower := strings.ToLower(output)
	return strings.Contains(lower, "already exists") && strings.Contains(lower, "branch")
}

type worktreeErr struct{ msg string }

func (e *worktreeErr) Error() string { return e.msg }

func validateRemote(remote string) (string, error) {
	clean := strings.TrimSpace(remote)
	if clean == "" {
		return "origin", nil
	}
	if strings.HasPrefix(clean, "-") || !validRemoteRe.MatchString(clean) {
		return "", fmt.Errorf("invalid git remote %q", remote)
	}
	return clean, nil
}

func validateRepoRelativePath(p string) (string, error) {
	if strings.TrimSpace(p) == "" || strings.ContainsAny(p, "\x00\r\n") {
		return "", fmt.Errorf("invalid file path %q", p)
	}
	if strings.HasPrefix(p, "-") {
		return "", fmt.Errorf("invalid file path %q (must not start with '-')", p)
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return "", fmt.Errorf("invalid file path %q (must be repo-relative)", p)
	}
	norm := strings.ReplaceAll(p, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("invalid file path %q (traversal not allowed)", p)
		}
	}
	return norm, nil
}

func validateRepoPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errors.New("at least one file path is required")
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		clean, err := validateRepoRelativePath(p)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	return out, nil
}

func canonicalComparePath(p string) string {
	clean := filepath.Clean(filepath.FromSlash(strings.TrimSpace(p)))
	if abs, err := filepath.Abs(clean); err == nil {
		clean = filepath.Clean(abs)
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = filepath.Clean(resolved)
	}
	if runtime.GOOS == "windows" {
		clean = strings.ToLower(clean)
	}
	return clean
}

// StageFiles stages the given repo-relative paths safely using `--`.
func StageFiles(ctx context.Context, repoPath string, paths []string) error {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	cleanPaths, err := validateRepoPaths(paths)
	if err != nil {
		return err
	}
	args := make([]string, 0, len(safeGitConfigArgs)+len(cleanPaths)+5)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "add", "--")
	args = append(args, cleanPaths...)
	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git add failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git add failed: %w", err)
	}
	return nil
}

// UnstageFiles unstages the given repo-relative paths safely, handling unborn HEAD repositories.
func UnstageFiles(ctx context.Context, repoPath string, paths []string) error {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	cleanPaths, err := validateRepoPaths(paths)
	if err != nil {
		return err
	}
	headArgs := make([]string, 0, len(readOnlyGitConfigArgs)+6)
	headArgs = append(headArgs, "--no-optional-locks")
	headArgs = append(headArgs, readOnlyGitConfigArgs...)
	headArgs = append(headArgs, "-C", cleanDir, "rev-parse", "--verify", "HEAD")
	_, _, _, hasHEAD := runGitSplitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, headArgs...)

	args := make([]string, 0, len(safeGitConfigArgs)+len(cleanPaths)+6)
	args = append(args, safeGitConfigArgs...)
	if hasHEAD == nil {
		args = append(args, "-C", cleanDir, "restore", "--staged", "--")
	} else {
		args = append(args, "-C", cleanDir, "rm", "--cached", "-r", "--")
	}
	args = append(args, cleanPaths...)
	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git unstage failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git unstage failed: %w", err)
	}
	return nil
}

// Commit creates a commit with message passed via stdin (`git commit -F -`) and returns the new HEAD commit hash.
func Commit(ctx context.Context, repoPath, message string) (string, error) {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(message, '\x00') {
		return "", errors.New("commit message contains invalid null byte")
	}
	trimmed := strings.TrimSpace(message)
	if trimmed == "" {
		return "", errors.New("commit message cannot be empty")
	}
	args := make([]string, 0, len(safeGitConfigArgs)+5)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "commit", "-F", "-")
	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, trimmed+"\n", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return "", fmt.Errorf("git commit failed: %s: %w", msg, err)
		}
		return "", fmt.Errorf("git commit failed: %w", err)
	}
	revArgs := make([]string, 0, len(readOnlyGitConfigArgs)+5)
	revArgs = append(revArgs, "--no-optional-locks")
	revArgs = append(revArgs, readOnlyGitConfigArgs...)
	revArgs = append(revArgs, "-C", cleanDir, "rev-parse", "HEAD")
	revOut, _, _, revErr := runGitSplitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, revArgs...)
	if revErr != nil {
		return "", fmt.Errorf("resolve commit hash: %w", revErr)
	}
	return strings.TrimSpace(string(revOut)), nil
}

// Push pushes to remote (defaults to "origin") and optional branch with strict ref/remote validation.
func Push(ctx context.Context, repoPath, remote, branch string, setUpstream bool) error {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	cleanRemote, err := validateRemote(remote)
	if err != nil {
		return err
	}
	cleanBranch := ""
	if strings.TrimSpace(branch) != "" {
		cleanBranch, err = validateBranch(cleanDir, branch)
		if err != nil {
			return err
		}
	}
	args := make([]string, 0, len(safeGitConfigArgs)+7)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "push")
	if setUpstream {
		args = append(args, "-u")
	}
	args = append(args, "--", cleanRemote)
	if cleanBranch != "" {
		args = append(args, cleanBranch)
	}
	out, truncated, err := runGitCtx(ctx, gitPullTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git push failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git push failed: %w", err)
	}
	return nil
}

// Fetch runs `git fetch -- <remote>` safely (defaults to "origin").
func Fetch(ctx context.Context, repoPath, remote string) error {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	cleanRemote, err := validateRemote(remote)
	if err != nil {
		return err
	}
	args := make([]string, 0, len(safeGitConfigArgs)+5)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "fetch", "--", cleanRemote)
	out, truncated, err := runGitCtx(ctx, gitPullTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git fetch failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git fetch failed: %w", err)
	}
	return nil
}

// DeleteBranch deletes a local branch, refusing HEAD, empty, invalid refs, or the checked-out branch.
func DeleteBranch(ctx context.Context, repoPath, branch string, force bool) error {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(branch)
	if raw == "" || strings.EqualFold(raw, "HEAD") || raw == "@" {
		return fmt.Errorf("refusing to delete branch %q", branch)
	}
	cleanBranch, err := validateBranch(cleanDir, raw)
	if err != nil {
		return err
	}
	if strings.EqualFold(cleanBranch, "HEAD") || cleanBranch == "@" {
		return fmt.Errorf("refusing to delete branch %q", branch)
	}
	headArgs := make([]string, 0, len(readOnlyGitConfigArgs)+7)
	headArgs = append(headArgs, "--no-optional-locks")
	headArgs = append(headArgs, readOnlyGitConfigArgs...)
	headArgs = append(headArgs, "-C", cleanDir, "symbolic-ref", "--short", "-q", "HEAD")
	if headOut, _, _, headErr := runGitSplitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, headArgs...); headErr == nil {
		if strings.TrimSpace(string(headOut)) == cleanBranch {
			return fmt.Errorf("refusing to delete currently checked-out branch %q", cleanBranch)
		}
	}
	flag := "-d"
	if force {
		flag = "-D"
	}
	args := make([]string, 0, len(safeGitConfigArgs)+6)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "branch", flag, "--", cleanBranch)
	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanDir)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git branch delete failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git branch delete failed: %w", err)
	}
	return nil
}

// ListWorktrees parses `git worktree list --porcelain`.
func ListWorktrees(ctx context.Context, repoPath string) ([]WorktreeInfo, error) {
	cleanDir, err := validateDir(repoPath)
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, len(readOnlyGitConfigArgs)+6)
	args = append(args, "--no-optional-locks")
	args = append(args, readOnlyGitConfigArgs...)
	args = append(args, "-C", cleanDir, "worktree", "list", "--porcelain")
	out, errOut, _, err := runGitSplitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, args...)
	if err != nil {
		msg := strings.TrimSpace(string(errOut))
		if msg != "" {
			return nil, fmt.Errorf("git worktree list failed: %s: %w", msg, err)
		}
		return nil, fmt.Errorf("git worktree list failed: %w", err)
	}
	return parseWorktreesPorcelain(string(out)), nil
}

func parseWorktreesPorcelain(raw string) []WorktreeInfo {
	var list []WorktreeInfo
	var cur *WorktreeInfo
	flush := func() {
		if cur != nil && cur.Path != "" {
			if len(list) == 0 {
				cur.IsMain = true
			}
			list = append(list, *cur)
		}
		cur = nil
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			if cur != nil {
				flush()
			}
			p := strings.TrimPrefix(line, "worktree ")
			cur = &WorktreeInfo{Path: filepath.Clean(filepath.FromSlash(p))}
		case cur == nil:
			continue
		case strings.HasPrefix(line, "HEAD "):
			cur.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "detached":
			cur.Detached = true
		case line == "bare":
			cur.Bare = true
		case line == "locked" || strings.HasPrefix(line, "locked "):
			cur.Locked = true
		case line == "prunable" || strings.HasPrefix(line, "prunable "):
			cur.Prunable = true
		}
	}
	flush()
	return list
}

// RemoveWorktree removes a linked Git worktree after canonical path checks, refusing the main worktree.
func RemoveWorktree(ctx context.Context, repoPath, wtPath string, force bool) error {
	cleanRepo, err := validateDir(repoPath)
	if err != nil {
		return err
	}
	cleanWT, err := validateDir(wtPath)
	if err != nil {
		return err
	}
	wtCanon := canonicalComparePath(cleanWT)
	repoCanon := canonicalComparePath(cleanRepo)
	if wtCanon == repoCanon {
		return errors.New("refusing to remove main repository worktree")
	}
	wts, err := ListWorktrees(ctx, cleanRepo)
	if err != nil {
		return err
	}
	var matched *WorktreeInfo
	for i := range wts {
		if canonicalComparePath(wts[i].Path) == wtCanon {
			matched = &wts[i]
			break
		}
	}
	if matched == nil {
		return fmt.Errorf("path %q is not a registered worktree of this repository", wtPath)
	}
	if matched.IsMain {
		return errors.New("refusing to remove main repository worktree")
	}
	args := make([]string, 0, len(safeGitConfigArgs)+7)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanRepo, "worktree", "remove")
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", cleanWT)
	out, truncated, err := runGitCtx(ctx, gitLocalTimeout, maxGitMetaBytes, "", args...)
	Invalidate(cleanRepo)
	Invalidate(cleanWT)
	if err != nil {
		msg := strings.TrimSpace(formatOutput(out, truncated, "[output truncated]"))
		if msg != "" {
			return fmt.Errorf("git worktree remove failed: %s: %w", msg, err)
		}
		return fmt.Errorf("git worktree remove failed: %w", err)
	}
	return nil
}
