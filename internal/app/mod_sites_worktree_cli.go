package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func (m *SitesModule) worktreeCLICommand() CLICommand {
	return CLICommand{
		Name:    "worktree",
		Summary: "Manage ephemeral branch worktree stacks: worktree up|list|down <site> [branch] [--clone-db]",
		Run: func(args []string) (any, error) {
			return m.runWorktreeCLI(args)
		},
	}
}

func (m *SitesModule) runWorktreeCLI(args []string) (any, error) {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return nil, fmt.Errorf("usage: worktree <up|list|down> <site> [branch] [--clone-db]")
	}
	action := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]

	switch action {
	case "list":
		siteFilter := ""
		if len(rest) > 0 {
			siteFilter = strings.TrimSpace(rest[0])
		}
		return m.api.ListWorktreeStacks(siteFilter)
	case "prompt":
		if len(rest) == 0 || strings.TrimSpace(rest[0]) == "" {
			return nil, fmt.Errorf("usage: worktree prompt <stackId>")
		}
		return m.api.GetWorktreeTeardownPrompt(strings.TrimSpace(rest[0]), true)
	case "up":
		req, err := parseWorktreeUpArgs(rest)
		if err != nil {
			return nil, err
		}
		return m.api.ProvisionWorktreeStack(req)
	case "down":
		target, branch, opts, err := parseWorktreeDownArgs(rest)
		if err != nil {
			return nil, err
		}
		_, deps, serr := m.state()
		if serr != nil {
			return nil, serr
		}
		if deps.DB == nil {
			return nil, fmt.Errorf("database unavailable")
		}
		stackID := target
		if branch != "" {
			st, ok, gerr := deps.DB.GetWorktreeStackBySiteAndBranch(target, branch)
			if gerr != nil {
				return nil, gerr
			}
			if !ok {
				if parent, perr := m.resolveWorktreeParentSite(target); perr == nil {
					st, ok, gerr = deps.DB.GetWorktreeStackBySiteAndBranch(parent.Domain, branch)
					if gerr != nil {
						return nil, gerr
					}
				}
			}
			if !ok {
				return nil, fmt.Errorf("worktree stack for site %q branch %q not found", target, branch)
			}
			stackID = st.ID
		}
		if err := m.api.TeardownWorktreeStackWithOptions(stackID, opts.force, opts.confirmProd, opts.runHooks, opts.redisConnID); err != nil {
			return nil, err
		}
		return map[string]any{"removed": true, "id": stackID}, nil
	default:
		return nil, fmt.Errorf("unknown worktree action %q (expected up, list, or down)", action)
	}
}

func parseWorktreeUpArgs(args []string) (WorktreeStackRequest, error) {
	var (
		req        WorktreeStackRequest
		positional []string
	)
	for i := 0; i < len(args); i++ {
		arg := strings.TrimSpace(args[i])
		switch {
		case arg == "--clone-db":
			req.CloneDB = true
		case arg == "--tls":
			req.EnableTLS = true
		case arg == "--run-hooks":
			req.RunHooks = true
		case arg == "--db-conn":
			if i+1 >= len(args) {
				return req, fmt.Errorf("--db-conn requires a connection ID")
			}
			i++
			// #nosec G602 -- Guarded by i+1 >= len(args) check above.
			req.DBConnID = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--db-conn="):
			req.DBConnID = strings.TrimSpace(strings.TrimPrefix(arg, "--db-conn="))
		case arg == "--redis-prefix":
			if i+1 >= len(args) {
				return req, fmt.Errorf("--redis-prefix requires a value")
			}
			i++
			// #nosec G602 -- Guarded by i+1 >= len(args) check above.
			req.RedisPrefix = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--redis-prefix="):
			req.RedisPrefix = strings.TrimSpace(strings.TrimPrefix(arg, "--redis-prefix="))
		case strings.HasPrefix(arg, "--"):
			return req, fmt.Errorf("unknown flag %q", arg)
		case arg != "":
			positional = append(positional, arg)
		}
	}
	if len(positional) < 2 {
		return req, fmt.Errorf("usage: worktree up <site> <branch> [--clone-db] [--db-conn <id>] [--tls] [--run-hooks]")
	}
	req.Site, req.Branch = positional[0], positional[1]
	return req, nil
}

func worktreeSlug(branch string) string {
	lower := strings.ToLower(strings.TrimSpace(branch))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteRune('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) > maxWorktreeSlugLen {
		res = strings.Trim(res[:maxWorktreeSlugLen], "-")
	}
	if res == "" {
		return "wt"
	}
	return res
}

func sanitizeCloneDBName(sourceDB, slug string) string {
	norm := func(s string) string {
		s = strings.ToLower(strings.TrimSpace(s))
		var b strings.Builder
		for _, r := range s {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
				b.WriteRune(r)
			} else {
				b.WriteRune('_')
			}
		}
		return strings.Trim(b.String(), "_")
	}
	src := norm(sourceDB)
	if src == "" {
		src = "db"
	}
	sl := norm(slug)
	if sl == "" {
		sl = "wt"
	}
	suffix := "_wt_" + sl
	if len(src)+len(suffix) > maxDBIdentLen {
		maxSrc := maxDBIdentLen - len(suffix)
		if maxSrc < 4 {
			maxSrc = 4
			suffix = suffix[:maxDBIdentLen-maxSrc]
		}
		src = strings.TrimRight(src[:maxSrc], "_")
	}
	name := src + suffix
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		name = "db_" + name
		if len(name) > maxDBIdentLen {
			name = name[:maxDBIdentLen]
		}
	}
	return name
}

func validateWorktreeBranchInput(branch string) (string, error) {
	b := strings.TrimSpace(branch)
	if b == "" {
		return "", fmt.Errorf("branch name is required")
	}
	if strings.HasPrefix(b, "-") || strings.Contains(b, "..") || strings.ContainsAny(b, "\x00\r\n\t ") {
		return "", fmt.Errorf("invalid branch name %q", branch)
	}
	return b, nil
}

func (m *SitesModule) resolveWorktreeParentSite(ref string) (vhosts.Site, error) {
	key := strings.TrimSpace(ref)
	if key == "" {
		return vhosts.Site{}, fmt.Errorf("site identifier is required")
	}
	for _, s := range m.ListSites() {
		if strings.EqualFold(s.ID, key) || strings.EqualFold(s.Domain, key) || strings.EqualFold(s.Name, key) {
			return s, nil
		}
	}
	return vhosts.Site{}, fmt.Errorf("site %q not found", ref)
}

func extractEnvValue(content, targetKey string) string {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	for _, line := range strings.Split(normalized, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		trimmed = strings.TrimPrefix(trimmed, "export ")
		k, v, ok := strings.Cut(trimmed, "=")
		if !ok || strings.TrimSpace(k) != targetKey {
			continue
		}
		val := strings.TrimSpace(v)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		return val
	}
	return ""
}

func resolveWorktreeDBCloneTarget(deps Deps, site vhosts.Site, slug, dbConnID string) (conn store.DBConnection, password, sourceDB, targetDB, targetPath string, err error) {
	if strings.TrimSpace(dbConnID) != "" {
		conn, password, err = deps.ResolveDBConnection(strings.TrimSpace(dbConnID))
		if err != nil {
			return store.DBConnection{}, "", "", "", "", err
		}
		if db.IsProdEnv(conn.Env) {
			return store.DBConnection{}, "", "", "", "", fmt.Errorf("refusing to clone database from production connection %q (env=%q)", conn.Label, conn.Env)
		}
		eng := strings.ToLower(strings.TrimSpace(conn.Engine))
		if eng == "sqlite" {
			sourceDB = strings.TrimSpace(conn.FilePath)
			if sourceDB == "" {
				return store.DBConnection{}, "", "", "", "", fmt.Errorf("SQLite connection %q has no filePath", conn.Label)
			}
			ext := filepath.Ext(sourceDB)
			stem := strings.TrimSuffix(filepath.Base(sourceDB), ext)
			if ext == "" {
				ext = ".sqlite"
			}
			targetPath = filepath.Join(filepath.Dir(sourceDB), stem+"-wt-"+slug+ext)
			return conn, "", sourceDB, filepath.Base(targetPath), targetPath, nil
		}
		sourceDB = strings.TrimSpace(conn.DatabaseName)
		if sourceDB == "" {
			return store.DBConnection{}, "", "", "", "", fmt.Errorf("connection %q has no databaseName configured", conn.Label)
		}
		targetDB = sanitizeCloneDBName(sourceDB, slug)
		return conn, password, sourceDB, targetDB, "", nil
	}

	// Auto-detect a local SQLite database referenced by the parent site's .env.
	if envContent, rerr := vhosts.ReadEnv(site.Path); rerr == nil && envContent != "" {
		dbVal := extractEnvValue(envContent, "DB_DATABASE")
		dbConn := strings.ToLower(extractEnvValue(envContent, "DB_CONNECTION"))
		if dbVal != "" && (dbConn == "sqlite" || strings.HasSuffix(strings.ToLower(dbVal), ".sqlite") || strings.HasSuffix(strings.ToLower(dbVal), ".sqlite3") || strings.HasSuffix(strings.ToLower(dbVal), ".db")) {
			srcPath := dbVal
			if !filepath.IsAbs(srcPath) {
				srcPath = filepath.Join(site.Path, filepath.FromSlash(srcPath))
			}
			if info, serr := os.Stat(srcPath); serr == nil && !info.IsDir() {
				ext := filepath.Ext(srcPath)
				stem := strings.TrimSuffix(filepath.Base(srcPath), ext)
				targetPath = filepath.Join(filepath.Dir(srcPath), stem+"-wt-"+slug+ext)
				conn = store.DBConnection{
					Label:    site.Name + " (sqlite)",
					Engine:   "sqlite",
					FilePath: srcPath,
					Env:      "local",
				}
				return conn, "", srcPath, filepath.Base(targetPath), targetPath, nil
			}
		}
	}

	return store.DBConnection{}, "", "", "", "", fmt.Errorf("no DB connection specified and no local SQLite database detected in %s", site.Domain)
}

func (m *SitesModule) validateWorktreeProxyRoute(deps Deps, stack store.WorktreeStack, site vhosts.Site) error {
	cfg := deps.Config()
	bindAddr, _, _ := resolveNativeProxyAddrs(cfg)
	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	}
	sitePHP := ""
	if site.Manifest != nil {
		sitePHP = site.Manifest.PHPVersion
	}
	phpPort := phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)

	rt := proxy.Route{
		Domain:      stack.Domain,
		DocRoot:     stack.WorktreePath,
		Runtime:     site.Runtime,
		BindAddress: bindAddr,
		ProxyPort:   site.ProxyPort,
		PHPPort:     phpPort,
	}
	if stack.TLSEnabled && stack.CertFile != "" && stack.KeyFile != "" {
		rt.TLSEnabled = true
		rt.CertFile = stack.CertFile
		rt.KeyFile = stack.KeyFile
	}
	_, err := proxy.NewRouteTable(rt)
	return err
}

func (m *SitesModule) removeWorktreeCertFiles(certsDir, domain string) {
	if strings.TrimSpace(certsDir) == "" || strings.TrimSpace(domain) == "" {
		return
	}
	if vhosts.ValidateDomain(domain) != nil {
		return
	}
	baseAbs, err := filepath.Abs(filepath.Clean(certsDir))
	if err != nil {
		return
	}
	for _, ext := range []string{".crt", ".key"} {
		cand := filepath.Join(baseAbs, domain+ext)
		if ok, werr := isPathWithin(baseAbs, cand); werr == nil && ok {
			_ = os.Remove(cand)
		}
	}
}
