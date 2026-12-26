package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/workspace"
)

// WorktreeTeardownPrompt exposes PR-close teardown metadata for a persisted worktree stack.
type WorktreeTeardownPrompt struct {
	StackID         string `json:"stackId"`
	Domain          string `json:"domain"`
	Branch          string `json:"branch"`
	PromptOnPRClose bool   `json:"promptOnPrClose"`
	HasClonedDB     bool   `json:"hasClonedDb"`
	HasRedisPrefix  bool   `json:"hasRedisPrefix"`
	HasPreTeardown  bool   `json:"hasPreTeardown"`
	RequiresConfirm bool   `json:"requiresConfirm"`
	Message         string `json:"message"`
}

const (
	maxWorktreeRedisScanIt = 64
	maxWorktreeRedisDel    = 2000
)

type worktreeDownFlags struct {
	force, confirmProd, runHooks bool
	redisConnID                  string
}

func parseWorktreeDownArgs(args []string) (target, branch string, opts worktreeDownFlags, err error) {
	var positional []string
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "":
		case arg == "--force":
			opts.force = true
		case arg == "--confirm-prod":
			opts.confirmProd = true
		case arg == "--run-hooks":
			opts.runHooks = true
		case arg == "--redis-conn":
			if i+1 >= len(args) {
				return "", "", opts, fmt.Errorf("--redis-conn requires a connection ID")
			}
			i++
			opts.redisConnID = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--redis-conn="):
			opts.redisConnID = strings.TrimSpace(strings.TrimPrefix(arg, "--redis-conn="))
		case strings.HasPrefix(arg, "--"):
			return "", "", opts, fmt.Errorf("unknown flag %q", arg)
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) == 0 {
		return "", "", opts, fmt.Errorf("usage: worktree down <site|stackId> [branch] [--force] [--run-hooks] [--redis-conn <id>] [--confirm-prod]")
	}
	target = positional[0]
	if len(positional) > 1 {
		branch = positional[1]
	}
	return target, branch, opts, nil
}

func loadWorktreeTemplate(repoPath string) *config.WorkspaceWorktreeTemplateV7 {
	mf, _, err := config.LoadWorkspaceManifestV7(repoPath)
	if err != nil || mf == nil {
		return nil
	}
	return mf.Worktree
}

func expandWorktreeRedisPrefix(raw, slug string) string {
	rp := strings.TrimSpace(raw)
	if rp == "" {
		return ""
	}
	rp = strings.ReplaceAll(rp, "{{slug}}", strings.ReplaceAll(slug, "-", "_"))
	if strings.ContainsAny(rp, "*?[]\\") {
		return ""
	}
	return rp
}

func applyWorktreeEnvOverrides(envContent string, overrides map[string]string) string {
	if len(overrides) == 0 {
		return envContent
	}
	lines := strings.Split(strings.ReplaceAll(envContent, "\r\n", "\n"), "\n")
	seen := make(map[string]bool, len(overrides))
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, _, ok := strings.Cut(trimmed, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if val, exists := overrides[key]; exists {
			lines[i] = key + "=" + val
			seen[key] = true
		}
	}
	for key, val := range overrides {
		if seen[key] {
			continue
		}
		lines = append(lines, key+"="+val)
	}
	out := strings.Join(lines, "\n")
	if !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out
}

func runTrustedWorktreeHooks(deps Deps, repoPath, workDir, phase string, hooks []string) error {
	if len(hooks) == 0 {
		return nil
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return fmt.Errorf("worktree %s hook blocked: trust store unavailable", phase)
	}
	st, err := workspace.NewTrustStore(&sqliteTrustBackend{db: deps.DB.SQL()}).Verify(repoPath)
	if err != nil || !st.Trusted {
		reason := "workspace is not trusted"
		if err != nil {
			reason = err.Error()
		} else if st.Reason != "" {
			reason = st.Reason
		}
		return fmt.Errorf("worktree %s hook blocked: %s", phase, reason)
	}
	for i, cmd := range hooks {
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			continue
		}
		res, rerr := workspaceHookRunner(deps, workDir, cmd)
		if rerr != nil {
			return fmt.Errorf("worktree %s hook[%d] failed: %w", phase, i, rerr)
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("worktree %s hook[%d] exited with code %d", phase, i, res.ExitCode)
		}
	}
	return nil
}

func resolveWorktreeBaseDirAndDomain(
	cfg config.Config,
	tpl *config.WorkspaceWorktreeTemplateV7,
	parentDomain, slug, fallbackRoot string,
) (baseDir, stackDomain string, err error) {
	baseDir = fallbackRoot
	candidateDir := strings.TrimSpace(cfg.Worktrees.BaseDir)
	if tpl != nil && strings.TrimSpace(tpl.BaseDir) != "" {
		candidateDir = strings.TrimSpace(tpl.BaseDir)
	}
	if candidateDir != "" {
		if !filepath.IsAbs(candidateDir) {
			candidateDir = filepath.Join(fallbackRoot, filepath.FromSlash(candidateDir))
		}
		cleanBase := filepath.Clean(candidateDir)
		if err := os.MkdirAll(cleanBase, 0o755); err != nil {
			return "", "", fmt.Errorf("create worktrees baseDir: %w", err)
		}
		baseDir = cleanBase
	}

	suffix := strings.Trim(strings.TrimSpace(cfg.Worktrees.DomainSuffix), ".")
	if tpl != nil && strings.TrimSpace(tpl.DomainSuffix) != "" {
		suffix = strings.Trim(strings.TrimSpace(tpl.DomainSuffix), ".")
	}
	if suffix != "" {
		parentStem := strings.TrimSuffix(strings.ToLower(parentDomain), "."+strings.ToLower(cfg.TLD))
		if parentStem == "" {
			parentStem = strings.ToLower(parentDomain)
		}
		stackDomain = strings.ToLower(slug + "." + parentStem + "." + suffix)
	} else {
		stackDomain = strings.ToLower(slug + "." + parentDomain)
	}
	if err := vhosts.ValidateLocalDomain(stackDomain, cfg.TLD); err != nil {
		return "", "", fmt.Errorf("derived worktree domain invalid: %w", err)
	}
	return baseDir, stackDomain, nil
}

func resolveWorktreeRedisConn(deps Deps, connID string) (store.DBConnection, string, error) {
	id := strings.TrimSpace(connID)
	if deps.DB != nil {
		if rc, found, gerr := deps.DB.GetRedisConnection(id); gerr == nil && found {
			pw := ""
			if rc.SecretRef != "" && deps.Secrets != nil {
				if sec, serr := deps.Secrets.Get(rc.SecretRef); serr == nil {
					pw = sec
				}
			}
			return rc.ToDBConnection(), pw, nil
		}
	}
	return deps.ResolveDBConnection(id)
}

func cleanupWorktreeRedisPrefix(deps Deps, connID, prefix string, confirmProd bool) (int64, error) {
	prefix = strings.TrimSpace(prefix)
	connID = strings.TrimSpace(connID)
	if prefix == "" || connID == "" {
		return 0, nil
	}
	if strings.ContainsAny(prefix, "*?[]\\") {
		return 0, fmt.Errorf("refusing Redis cleanup for unsafe prefix %q", prefix)
	}
	conn, pass, err := resolveWorktreeRedisConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if db.IsProdEnv(conn.Env) && !confirmProd {
		return 0, fmt.Errorf("blocked: Redis prefix cleanup on production connection %q requires confirmProd=true", conn.Label)
	}
	safeMode := true
	if deps.Config != nil {
		safeMode = deps.Config().SafeModeDefault
	}
	if err := redisx.ValidateCommand("DEL __dev0_wt_check", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}
	client := redisx.NewClient(deps.DialSSH)
	defer client.ClosePools()
	var (
		cursor  uint64
		keys    []string
		deleted int64
	)
	for iter := 0; iter < maxWorktreeRedisScanIt && len(keys) < maxWorktreeRedisDel; iter++ {
		res, serr := client.Scan(conn, pass, prefix+"*", cursor, 100)
		if serr != nil {
			return deleted, serr
		}
		for _, k := range res.Keys {
			if strings.HasPrefix(k.Key, prefix) && len(keys) < maxWorktreeRedisDel {
				keys = append(keys, k.Key)
			}
		}
		cursor = res.Cursor
		if cursor == 0 {
			break
		}
	}
	if len(keys) > 0 {
		deleted, err = client.DeleteKeys(conn, pass, keys)
	}
	return deleted, err
}

// GetWorktreeTeardownPrompt returns PR-close teardown prompt metadata for a worktree stack.
func (api *SitesAPI) GetWorktreeTeardownPrompt(stackID string, prClosed bool) (WorktreeTeardownPrompt, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return WorktreeTeardownPrompt{}, err
	}
	if deps.DB == nil {
		return WorktreeTeardownPrompt{}, fmt.Errorf("database unavailable")
	}
	stack, ok, err := deps.DB.GetWorktreeStack(stackID)
	if err != nil {
		return WorktreeTeardownPrompt{}, err
	}
	if !ok {
		return WorktreeTeardownPrompt{}, fmt.Errorf("worktree stack %q not found", stackID)
	}
	tpl := loadWorktreeTemplate(stack.RepoPath)
	promptPR := prClosed && tpl != nil && tpl.PromptOnPRClose
	hasPre := tpl != nil && len(tpl.PreTeardown) > 0
	hasDB := stack.ClonedDBPath != "" || stack.ClonedDB != ""
	hasRedis := strings.TrimSpace(stack.RedisPrefix) != ""
	msg := fmt.Sprintf("Tear down worktree stack %s (%s)?", stack.Domain, stack.Branch)
	if promptPR {
		msg = fmt.Sprintf("PR for %s closed. Tear down worktree stack %s?", stack.Branch, stack.Domain)
	}
	return WorktreeTeardownPrompt{
		StackID:         stack.ID,
		Domain:          stack.Domain,
		Branch:          stack.Branch,
		PromptOnPRClose: promptPR,
		HasClonedDB:     hasDB,
		HasRedisPrefix:  hasRedis,
		HasPreTeardown:  hasPre,
		RequiresConfirm: hasDB || hasRedis,
		Message:         msg,
	}, nil
}
