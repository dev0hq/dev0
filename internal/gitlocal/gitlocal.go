package gitlocal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	maxGitMetaBytes   = 256 << 10 // 256 KiB
	maxGitDiffBytes   = 1 << 20   // 1 MiB
	cmdWaitDelay      = 2 * time.Second
	gitInspectTimeout = 2500 * time.Millisecond
	gitLocalTimeout   = 10 * time.Second
	gitPullTimeout    = 45 * time.Second
	gitCacheTTL       = 15 * time.Second
)

var (
	nonInteractiveGitEnv = []string{
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
	}
	safeGitConfigArgs     = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath="}
	readOnlyGitConfigArgs = []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=", "-c", "core.pager=cat"}

	gitExeOnce sync.Once
	gitExePath = "git"

	gitEnvOnce sync.Once
	gitBaseEnv []string

	gitCacheMu sync.Mutex
	gitCache   = make(map[string]gitCacheEntry)

	validRemoteRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// Status summarizes local repository health shown as badges on each site.
type Status struct {
	IsRepo  bool   `json:"isRepo"`
	Branch  string `json:"branch"`
	Dirty   int    `json:"dirty"`
	Ahead   int    `json:"ahead"`
	Behind  int    `json:"behind"`
	Remote  string `json:"remote"`
	Summary string `json:"summary"`
}

// WorktreeInfo describes a Git worktree reported by `git worktree list --porcelain`.
type WorktreeInfo struct {
	Path     string `json:"path"`
	Head     string `json:"head"`
	Branch   string `json:"branch"`
	IsMain   bool   `json:"isMain"`
	Detached bool   `json:"detached"`
	Bare     bool   `json:"bare"`
	Locked   bool   `json:"locked"`
	Prunable bool   `json:"prunable"`
}

type fileStamp struct {
	exists  bool
	modUnix int64
	size    int64
}

type gitCacheEntry struct {
	status     Status
	headStamp  fileStamp
	indexStamp fileStamp
	expiresAt  time.Time
}

func statStamp(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{
		exists:  true,
		modUnix: info.ModTime().UnixNano(),
		size:    info.Size(),
	}
}

func resolveGitExe() string {
	gitExeOnce.Do(func() {
		if p, err := exec.LookPath("git"); err == nil && p != "" {
			gitExePath = p
		}
	})
	return gitExePath
}

func nonInteractiveEnv() []string {
	gitEnvOnce.Do(func() {
		base := os.Environ()
		env := make([]string, 0, len(base)+len(nonInteractiveGitEnv))
		env = append(env, base...)
		env = append(env, nonInteractiveGitEnv...)
		gitBaseEnv = env
	})
	return gitBaseEnv
}

// Invalidate drops the cached status for dir so the next Inspect refreshes immediately.
func Invalidate(dir string) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return
	}
	gitCacheMu.Lock()
	delete(gitCache, cleanDir)
	gitCacheMu.Unlock()
}

func readOriginURLFromConfig(gitDir string, isDir bool) (string, bool) {
	if !isDir {
		return "", false
	}
	f, err := os.Open(filepath.Join(gitDir, "config"))
	if err != nil {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxGitMetaBytes+1))
	_ = f.Close()
	if err != nil || len(raw) > maxGitMetaBytes {
		return "", false
	}
	inOrigin := false
	originURL := ""
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				return "", false
			}
			header := strings.TrimSpace(line[1:end])
			lowerHeader := strings.ToLower(header)
			if lowerHeader == "include" || strings.HasPrefix(lowerHeader, "includeif ") || strings.HasPrefix(lowerHeader, "includeif\t") || strings.HasPrefix(lowerHeader, "url ") || strings.HasPrefix(lowerHeader, "url\t") {
				return "", false
			}
			inOrigin = isRemoteOriginSection(header)
			continue
		}
		if !inOrigin {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		if key != "url" {
			continue
		}
		val := stripConfigComment(strings.TrimSpace(line[eq+1:]))
		val = strings.TrimSpace(val)
		if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
			val = val[1 : len(val)-1]
		}
		if val != "" {
			originURL = val
		}
	}
	if originURL == "" {
		return "", false
	}
	return originURL, true
}

func isRemoteOriginSection(header string) bool {
	if len(header) < len("remote") {
		return false
	}
	if !strings.EqualFold(header[:6], "remote") {
		return false
	}
	rest := strings.TrimSpace(header[6:])
	if len(rest) < 2 || rest[0] != '"' || rest[len(rest)-1] != '"' {
		return false
	}
	return rest[1:len(rest)-1] == "origin"
}

func stripConfigComment(val string) string {
	inQuote := false
	escaped := false
	for i := 0; i < len(val); i++ {
		ch := val[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && inQuote {
			escaped = true
			continue
		}
		if ch == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (ch == '#' || ch == ';') {
			return val[:i]
		}
	}
	return val
}

func runGitCtx(ctx context.Context, timeout time.Duration, maxBytes int, stdin string, args ...string) ([]byte, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, resolveGitExe(), args...)
	cmd.WaitDelay = cmdWaitDelay
	winproc.ConfigureHiddenWindow(cmd)
	cmd.Env = nonInteractiveEnv()
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	out := winproc.NewCappedBuffer(maxBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), out.Truncated(), err
}

func runGitSplitCtx(ctx context.Context, timeout time.Duration, maxBytes int, args ...string) (stdout, stderr []byte, truncated bool, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, resolveGitExe(), args...)
	cmd.WaitDelay = cmdWaitDelay
	winproc.ConfigureHiddenWindow(cmd)
	cmd.Env = nonInteractiveEnv()
	outBuf := winproc.NewCappedBuffer(maxBytes)
	errBuf := winproc.NewCappedBuffer(maxBytes)
	cmd.Stdout = outBuf
	cmd.Stderr = errBuf
	err = cmd.Run()
	return outBuf.Bytes(), errBuf.Bytes(), outBuf.Truncated() || errBuf.Truncated(), err
}

func runGit(timeout time.Duration, maxBytes int, args ...string) ([]byte, bool, error) {
	return runGitCtx(context.Background(), timeout, maxBytes, "", args...)
}

func runGitSplit(timeout time.Duration, maxBytes int, args ...string) (stdout, stderr []byte, truncated bool, err error) {
	return runGitSplitCtx(context.Background(), timeout, maxBytes, args...)
}

func formatOutput(out []byte, truncated bool, notice string) string {
	s := string(out)
	if truncated {
		if notice == "" {
			notice = "[output truncated]"
		}
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		s += notice
	}
	return s
}

func validateDir(dir string) (string, error) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") {
		return "", fmt.Errorf("invalid git directory %q", dir)
	}
	clean := filepath.Clean(trimmed)
	if strings.HasPrefix(clean, "-") {
		return "", fmt.Errorf("invalid git directory %q", dir)
	}
	return clean, nil
}

func validateBranch(dir, branch string) (string, error) {
	clean := strings.TrimSpace(branch)
	if clean == "" || strings.HasPrefix(clean, "-") || strings.ContainsAny(clean, "\x00\r\n") {
		return "", fmt.Errorf("invalid branch name %q", branch)
	}
	args := make([]string, 0, len(safeGitConfigArgs)+6)
	args = append(args, "--no-optional-locks")
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", dir, "check-ref-format", "--branch", clean)
	if _, _, err := runGit(gitLocalTimeout, maxGitMetaBytes, args...); err != nil {
		return "", fmt.Errorf("invalid branch name %q", branch)
	}
	return clean, nil
}

// Inspect gathers branch, dirty count, ahead/behind, and origin remote with a short TTL cache.
func Inspect(dir string) Status {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return Status{}
	}
	gitDir := filepath.Join(cleanDir, ".git")
	gitInfo, err := os.Stat(gitDir)
	if err != nil {
		return Status{}
	}
	isGitDir := gitInfo.IsDir()
	headStamp := statStamp(filepath.Join(gitDir, "HEAD"))
	indexStamp := statStamp(filepath.Join(gitDir, "index"))
	now := time.Now()

	gitCacheMu.Lock()
	if entry, ok := gitCache[cleanDir]; ok && now.Before(entry.expiresAt) && entry.headStamp == headStamp && entry.indexStamp == indexStamp {
		gs := entry.status
		gitCacheMu.Unlock()
		return gs
	}
	gitCacheMu.Unlock()

	statusArgs := make([]string, 0, len(readOnlyGitConfigArgs)+6)
	statusArgs = append(statusArgs, "--no-optional-locks")
	statusArgs = append(statusArgs, readOnlyGitConfigArgs...)
	statusArgs = append(statusArgs, "-C", cleanDir, "status", "--porcelain=v2", "--branch")
	out, _, _, err := runGitSplit(gitInspectTimeout, maxGitMetaBytes, statusArgs...)
	if err != nil {
		return Status{IsRepo: true, Branch: "unknown", Summary: "git error"}
	}
	gs := Status{IsRepo: true, Branch: "detached"}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "# branch.head "):
			gs.Branch = strings.TrimPrefix(line, "# branch.head ")
		case strings.HasPrefix(line, "# branch.ab "):
			parts := strings.Fields(strings.TrimPrefix(line, "# branch.ab "))
			for _, p := range parts {
				if strings.HasPrefix(p, "+") {
					gs.Ahead, _ = strconv.Atoi(strings.TrimPrefix(p, "+"))
				} else if strings.HasPrefix(p, "-") {
					gs.Behind, _ = strconv.Atoi(strings.TrimPrefix(p, "-"))
				}
			}
		case line != "" && !strings.HasPrefix(line, "#"):
			gs.Dirty++
		}
	}
	if remoteURL, ok := readOriginURLFromConfig(gitDir, isGitDir); ok {
		gs.Remote = remoteURL
	} else {
		remoteArgs := make([]string, 0, len(readOnlyGitConfigArgs)+6)
		remoteArgs = append(remoteArgs, "--no-optional-locks")
		remoteArgs = append(remoteArgs, readOnlyGitConfigArgs...)
		remoteArgs = append(remoteArgs, "-C", cleanDir, "remote", "get-url", "origin")
		if rOut, _, _, err := runGitSplit(gitInspectTimeout, maxGitMetaBytes, remoteArgs...); err == nil {
			gs.Remote = strings.TrimSpace(string(rOut))
		}
	}
	if gs.Dirty == 0 && gs.Ahead == 0 && gs.Behind == 0 {
		gs.Summary = "clean"
	} else {
		var parts []string
		if gs.Dirty > 0 {
			parts = append(parts, fmt.Sprintf("%d dirty", gs.Dirty))
		}
		if gs.Ahead > 0 {
			parts = append(parts, fmt.Sprintf("+%d", gs.Ahead))
		}
		if gs.Behind > 0 {
			parts = append(parts, fmt.Sprintf("-%d", gs.Behind))
		}
		gs.Summary = strings.Join(parts, " ")
	}

	gitCacheMu.Lock()
	if len(gitCache) > 256 {
		for k, v := range gitCache {
			if now.After(v.expiresAt) {
				delete(gitCache, k)
			}
		}
	}
	gitCache[cleanDir] = gitCacheEntry{
		status:     gs,
		headStamp:  headStamp,
		indexStamp: indexStamp,
		expiresAt:  now.Add(gitCacheTTL),
	}
	gitCacheMu.Unlock()
	return gs
}

// Diff returns uncommitted diff (or short status when clean) for a local project repository.
func Diff(dir string) (string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(readOnlyGitConfigArgs)+6)
	args = append(args, "--no-optional-locks")
	args = append(args, readOnlyGitConfigArgs...)
	args = append(args, "-C", cleanDir, "diff", "--no-ext-diff", "--no-textconv")
	out, truncated, err := runGit(gitLocalTimeout, maxGitDiffBytes, args...)
	if err != nil {
		return formatOutput(out, truncated, "[diff truncated at 1 MiB]"), err
	}
	if len(strings.TrimSpace(string(out))) == 0 {
		statusArgs := make([]string, 0, len(readOnlyGitConfigArgs)+5)
		statusArgs = append(statusArgs, "--no-optional-locks")
		statusArgs = append(statusArgs, readOnlyGitConfigArgs...)
		statusArgs = append(statusArgs, "-C", cleanDir, "status", "-s")
		out, truncated, _ = runGit(gitLocalTimeout, maxGitDiffBytes, statusArgs...)
	}
	return formatOutput(out, truncated, "[diff truncated at 1 MiB]"), nil
}

// ListBranches returns local branch names.
func ListBranches(dir string) ([]string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, len(readOnlyGitConfigArgs)+5)
	args = append(args, "--no-optional-locks")
	args = append(args, readOnlyGitConfigArgs...)
	args = append(args, "-C", cleanDir, "branch", "--format=%(refname:short)")
	out, _, _, err := runGitSplit(gitLocalTimeout, maxGitMetaBytes, args...)
	if err != nil {
		return nil, err
	}
	var branches []string
	for _, line := range strings.Split(string(out), "\n") {
		if b := strings.TrimSpace(line); b != "" {
			branches = append(branches, b)
		}
	}
	return branches, nil
}

// Checkout switches branches safely without shell interpolation.
func Checkout(dir, branch string) (string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return "", err
	}
	cleanBranch, err := validateBranch(cleanDir, branch)
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(safeGitConfigArgs)+5)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "checkout", cleanBranch, "--")
	out, truncated, err := runGit(gitLocalTimeout, maxGitMetaBytes, args...)
	Invalidate(cleanDir)
	return formatOutput(out, truncated, "[output truncated]"), err
}

// FetchAndCheckout fetches branch from origin and checks it out using strict ref validation.
func FetchAndCheckout(dir, branch string) (string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return "", err
	}
	cleanBranch, err := validateBranch(cleanDir, branch)
	if err != nil {
		return "", err
	}
	fetchArgs := make([]string, 0, len(safeGitConfigArgs)+5)
	fetchArgs = append(fetchArgs, safeGitConfigArgs...)
	fetchArgs = append(fetchArgs, "-C", cleanDir, "fetch", "origin", cleanBranch)
	out, trunc, err := runGit(gitPullTimeout, maxGitMetaBytes, fetchArgs...)
	if err != nil {
		return formatOutput(out, trunc, "[output truncated]"), err
	}
	coArgs := make([]string, 0, len(safeGitConfigArgs)+5)
	coArgs = append(coArgs, safeGitConfigArgs...)
	coArgs = append(coArgs, "-C", cleanDir, "checkout", cleanBranch, "--")
	out2, trunc2, err2 := runGit(gitLocalTimeout, maxGitMetaBytes, coArgs...)
	Invalidate(cleanDir)
	return formatOutput(out, trunc, "[output truncated]") + "\n" + formatOutput(out2, trunc2, "[output truncated]"), err2
}

// Pull performs `git pull --ff-only`.
func Pull(dir string) (string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(safeGitConfigArgs)+4)
	args = append(args, safeGitConfigArgs...)
	args = append(args, "-C", cleanDir, "pull", "--ff-only")
	out, truncated, err := runGit(gitPullTimeout, maxGitMetaBytes, args...)
	Invalidate(cleanDir)
	return formatOutput(out, truncated, "[output truncated]"), err
}

// Stash runs `git stash push -u` or `git stash pop`.
func Stash(dir, action string) (string, error) {
	cleanDir, err := validateDir(dir)
	if err != nil {
		return "", err
	}
	args := make([]string, 0, len(safeGitConfigArgs)+5)
	args = append(args, safeGitConfigArgs...)
	if strings.EqualFold(action, "pop") {
		args = append(args, "-C", cleanDir, "stash", "pop")
	} else {
		args = append(args, "-C", cleanDir, "stash", "push", "-u")
	}
	out, truncated, err := runGit(gitLocalTimeout, maxGitMetaBytes, args...)
	Invalidate(cleanDir)
	return formatOutput(out, truncated, "[output truncated]"), err
}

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
