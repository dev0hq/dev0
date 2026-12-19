package gitlocal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func runGit(timeout time.Duration, maxBytes int, args ...string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolveGitExe(), args...)
	cmd.WaitDelay = cmdWaitDelay
	winproc.ConfigureHiddenWindow(cmd)
	cmd.Env = nonInteractiveEnv()
	out := winproc.NewCappedBuffer(maxBytes)
	cmd.Stdout = out
	cmd.Stderr = out
	err := cmd.Run()
	return out.Bytes(), out.Truncated(), err
}

func runGitSplit(timeout time.Duration, maxBytes int, args ...string) (stdout, stderr []byte, truncated bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, resolveGitExe(), args...)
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
