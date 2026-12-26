package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

// WorktreeStackRequest configures ProvisionWorktreeStack.
type WorktreeStackRequest struct {
	Site        string `json:"site"`                  // site ID, domain, or name
	Branch      string `json:"branch"`                // git branch name
	CloneDB     bool   `json:"cloneDb,omitempty"`     // opt-in isolated database clone
	DBConnID    string `json:"dbConnId,omitempty"`    // optional saved DB connection ID
	EnableTLS   bool   `json:"enableTls,omitempty"`   // generate leaf TLS cert (inherits parent site TLS if enabled)
	RedisPrefix string `json:"redisPrefix,omitempty"` // optional REDIS_PREFIX override
}

const (
	maxWorktreeSlugLen = 50
	maxDBIdentLen      = 63
	worktreeOpTimeout  = 2 * time.Minute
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
	case "up":
		req, err := parseWorktreeUpArgs(rest)
		if err != nil {
			return nil, err
		}
		return m.api.ProvisionWorktreeStack(req)
	case "down":
		target, branch, force, err := parseWorktreeDownArgs(rest)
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
				// Also allow matching by site name resolved via ListSites.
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
		if err := m.api.TeardownWorktreeStack(stackID, force); err != nil {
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
		case arg == "--db-conn":
			if i+1 >= len(args) {
				return req, fmt.Errorf("--db-conn requires a connection ID")
			}
			i++
			req.DBConnID = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--db-conn="):
			req.DBConnID = strings.TrimSpace(strings.TrimPrefix(arg, "--db-conn="))
		case arg == "--redis-prefix":
			if i+1 >= len(args) {
				return req, fmt.Errorf("--redis-prefix requires a value")
			}
			i++
			req.RedisPrefix = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "--redis-prefix="):
			req.RedisPrefix = strings.TrimSpace(strings.TrimPrefix(arg, "--redis-prefix="))
		case strings.HasPrefix(arg, "--"):
			return req, fmt.Errorf("unknown flag %q", arg)
		default:
			if arg != "" {
				positional = append(positional, arg)
			}
		}
	}
	if len(positional) < 2 {
		return req, fmt.Errorf("usage: worktree up <site> <branch> [--clone-db] [--db-conn <id>] [--tls]")
	}
	req.Site = positional[0]
	req.Branch = positional[1]
	return req, nil
}

func parseWorktreeDownArgs(args []string) (target, branch string, force bool, err error) {
	var positional []string
	for _, raw := range args {
		arg := strings.TrimSpace(raw)
		if arg == "" {
			continue
		}
		if arg == "--force" {
			force = true
			continue
		}
		if strings.HasPrefix(arg, "--") {
			return "", "", false, fmt.Errorf("unknown flag %q", arg)
		}
		positional = append(positional, arg)
	}
	if len(positional) == 0 {
		return "", "", false, fmt.Errorf("usage: worktree down <site|stackId> [branch] [--force]")
	}
	target = positional[0]
	if len(positional) > 1 {
		branch = positional[1]
	}
	return target, branch, force, nil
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

// ProvisionWorktreeStack creates an isolated Git worktree environment with optional DB clone,
// atomic .env rewrite, leaf TLS cert, registered site/route validation, and SQLite persistence.
func (api *SitesAPI) ProvisionWorktreeStack(req WorktreeStackRequest) (store.WorktreeStack, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.WorktreeStack{}, err
	}
	if deps.DB == nil {
		return store.WorktreeStack{}, fmt.Errorf("database unavailable")
	}
	branch, err := validateWorktreeBranchInput(req.Branch)
	if err != nil {
		return store.WorktreeStack{}, err
	}
	parent, err := api.m.resolveWorktreeParentSite(req.Site)
	if err != nil {
		return store.WorktreeStack{}, err
	}

	cfg := deps.Config()
	var wwwRoot string
	if len(cfg.WWWRoots) > 0 {
		cleanSitePath, verr := validateDirInRoots(parent.Path, cfg.WWWRoots)
		if verr == nil {
			parent.Path = cleanSitePath
			wwwRoot = cfg.WWWRoots[0]
		} else if parent.Manual {
			cleanSitePath, merr := validateExistingLocalDir(parent.Path)
			if merr != nil {
				return store.WorktreeStack{}, fmt.Errorf("invalid site directory: %w", merr)
			}
			parent.Path = cleanSitePath
			wwwRoot = filepath.Dir(cleanSitePath)
		} else {
			return store.WorktreeStack{}, verr
		}
	} else {
		cleanSitePath, merr := validateExistingLocalDir(parent.Path)
		if merr != nil {
			return store.WorktreeStack{}, fmt.Errorf("invalid site directory: %w", merr)
		}
		parent.Path = cleanSitePath
		wwwRoot = filepath.Dir(cleanSitePath)
	}

	slug := worktreeSlug(branch)
	stackDomain := strings.ToLower(slug + "." + parent.Domain)
	if err := vhosts.ValidateLocalDomain(stackDomain, cfg.TLD); err != nil {
		return store.WorktreeStack{}, fmt.Errorf("derived worktree domain invalid: %w", err)
	}

	// Reuse existing stack ID when re-provisioning the same site+branch so unique constraints hold.
	stackID := ""
	if existing, ok, gerr := deps.DB.GetWorktreeStackBySiteAndBranch(parent.Domain, slug); gerr == nil && ok {
		stackID = existing.ID
	} else {
		newID, ierr := store.NewSecretRef("wt")
		if ierr != nil {
			return store.WorktreeStack{}, ierr
		}
		stackID = newID
	}

	parentCtx := context.Background()
	if deps.StopCtx != nil {
		parentCtx = deps.StopCtx
	}
	ctx, cancel := context.WithTimeout(parentCtx, worktreeOpTimeout)
	defer cancel()

	// Validate DB clone target and prod guard BEFORE creating worktree or mutating disk.
	var (
		cloneConn  store.DBConnection
		clonePass  string
		sourceDB   string
		clonedDB   string
		clonedPath string
		didCloneDB bool
		dbEngine   string
		dbConnID   string
	)
	if req.CloneDB {
		cloneConn, clonePass, sourceDB, clonedDB, clonedPath, err = resolveWorktreeDBCloneTarget(deps, parent, slug, req.DBConnID)
		if err != nil {
			return store.WorktreeStack{}, err
		}
		dbEngine = strings.ToLower(strings.TrimSpace(cloneConn.Engine))
		dbConnID = cloneConn.ID
	}

	wtPath, err := checkoutBranchWorktreeShared(ctx, deps, "", parent.Path, branch, wwwRoot)
	if err != nil {
		return store.WorktreeStack{}, err
	}

	rollbackWorktree := func() {
		if rerr := gitlocal.RemoveWorktree(context.Background(), parent.Path, wtPath, false); rerr != nil {
			deps.Log("worktree", "warn", fmt.Sprintf("rollback worktree %s: %v", filepath.Base(wtPath), rerr))
		}
	}

	rollbackClone := func() {
		if !didCloneDB {
			return
		}
		mgr := db.NewManager(deps.DialSSH)
		if dbEngine == "sqlite" {
			_ = db.DropSQLiteClone(clonedPath, sourceDB)
		} else {
			_ = mgr.DropClonedDatabase(context.Background(), cloneConn, clonePass, clonedDB)
		}
	}

	if req.CloneDB {
		mgr := db.NewManager(deps.DialSSH)
		targetArg := clonedDB
		if dbEngine == "sqlite" {
			targetArg = clonedPath
		}
		if _, err := mgr.CloneDatabase(ctx, cloneConn, clonePass, sourceDB, targetArg); err != nil {
			rollbackWorktree()
			return store.WorktreeStack{}, err
		}
		didCloneDB = true
	}

	enableTLS := req.EnableTLS || parent.TLSEnabled
	var certFile, keyFile string
	if enableTLS {
		if deps.Paths.CertsDir == "" {
			rollbackClone()
			return store.WorktreeStack{}, fmt.Errorf("certs directory unavailable")
		}
		crt, key, _, terr := vhosts.EnsureSiteCert(deps.Paths.CertsDir, stackDomain, nil, cfg.TLD)
		if terr != nil {
			rollbackClone()
			return store.WorktreeStack{}, fmt.Errorf("provision TLS cert: %w", terr)
		}
		certFile = crt
		keyFile = key
	}

	scheme := "http"
	if enableTLS {
		scheme = "https"
	}
	redisPrefix := strings.TrimSpace(req.RedisPrefix)
	if redisPrefix == "" && req.CloneDB {
		redisPrefix = strings.ReplaceAll(slug, "-", "_") + "_"
	}
	dbEnvVal := ""
	if req.CloneDB {
		if dbEngine == "sqlite" {
			dbEnvVal = clonedPath
		} else {
			dbEnvVal = clonedDB
		}
	}
	envOpts := vhosts.EnvRewriteOptions{
		AppURL:      scheme + "://" + stackDomain,
		DBDatabase:  dbEnvVal,
		RedisPrefix: redisPrefix,
	}

	// If worktree has no .env yet, seed it from parent site's .env before applying atomic rewrite.
	envBackup := ""
	wtEnvPath := filepath.Join(wtPath, ".env")
	if _, serr := os.Stat(wtEnvPath); os.IsNotExist(serr) {
		if parentEnv, rerr := vhosts.ReadEnv(parent.Path); rerr == nil && parentEnv != "" {
			nextEnv, aerr := vhosts.ApplyEnvRewrite(parentEnv, envOpts)
			if aerr != nil {
				rollbackClone()
				return store.WorktreeStack{}, aerr
			}
			envBackup, err = vhosts.WriteEnv(wtPath, nextEnv)
		} else {
			envBackup, err = vhosts.RewriteEnv(wtPath, envOpts)
		}
	} else {
		envBackup, err = vhosts.RewriteEnv(wtPath, envOpts)
	}
	if err != nil {
		rollbackClone()
		return store.WorktreeStack{}, fmt.Errorf("rewrite worktree .env: %w", err)
	}

	stack := store.WorktreeStack{
		ID:           stackID,
		SiteID:       parent.ID,
		SiteDomain:   strings.ToLower(parent.Domain),
		RepoPath:     parent.Path,
		Branch:       branch,
		Slug:         slug,
		WorktreePath: wtPath,
		Domain:       stackDomain,
		TLSEnabled:   enableTLS,
		CertFile:     certFile,
		KeyFile:      keyFile,
		DBConnID:     dbConnID,
		DBEngine:     dbEngine,
		SourceDB:     sourceDB,
		ClonedDB:     clonedDB,
		ClonedDBPath: clonedPath,
		RedisPrefix:  redisPrefix,
		EnvBackup:    envBackup,
		Status:       "active",
	}

	if err := api.m.validateWorktreeProxyRoute(deps, stack, parent); err != nil {
		rollbackClone()
		return store.WorktreeStack{}, fmt.Errorf("validate proxy route: %w", err)
	}

	regSite := store.RegisteredSite{
		ID:         stack.ID,
		Domain:     stack.Domain,
		Path:       stack.WorktreePath,
		Runtime:    parent.Runtime,
		ProxyPort:  parent.ProxyPort,
		TLSEnabled: stack.TLSEnabled,
	}
	if err := deps.DB.SaveRegisteredSite(regSite); err != nil {
		rollbackClone()
		return store.WorktreeStack{}, fmt.Errorf("register worktree site: %w", err)
	}
	if err := deps.DB.SaveWorktreeStack(stack); err != nil {
		_ = deps.DB.DeleteRegisteredSite(stack.ID)
		rollbackClone()
		return store.WorktreeStack{}, fmt.Errorf("save worktree stack: %w", err)
	}

	vhosts.InvalidateSitesCache()
	api.m.refreshRunningDNSDomains(deps)
	api.m.reloadNativeProxyIfRunning()
	deps.Log("worktree", "ok", fmt.Sprintf("provisioned %s -> %s (dbCloned=%v tls=%v)", stack.Domain, filepath.Base(stack.WorktreePath), req.CloneDB, stack.TLSEnabled))
	return stack, nil
}

// ListWorktreeStacks returns persisted ephemeral branch worktree stacks, optionally filtered by site.
func (api *SitesAPI) ListWorktreeStacks(siteFilter string) ([]store.WorktreeStack, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil {
		return []store.WorktreeStack{}, nil
	}
	return deps.DB.ListWorktreeStacks(siteFilter)
}

// TeardownWorktreeStack removes a worktree stack's cloned DB (with fail-closed prod guard),
// linked Git worktree, leaf TLS cert, registered site entry, and metadata record.
func (api *SitesAPI) TeardownWorktreeStack(stackID string, force bool) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil {
		return fmt.Errorf("database unavailable")
	}
	stack, ok, err := deps.DB.GetWorktreeStack(stackID)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("worktree stack %q not found", stackID)
	}

	parentCtx := context.Background()
	if deps.StopCtx != nil {
		parentCtx = deps.StopCtx
	}
	ctx, cancel := context.WithTimeout(parentCtx, worktreeOpTimeout)
	defer cancel()

	// Check fail-closed prod guard BEFORE removing worktree or dropping DB.
	var (
		hasDBToDrop bool
		dropConn    store.DBConnection
		dropPass    string
		dropTarget  string
		dbResolved  bool
	)
	if stack.ClonedDBPath != "" || stack.ClonedDB != "" {
		hasDBToDrop = true
		if stack.DBConnID != "" {
			conn, password, rerr := deps.ResolveDBConnection(stack.DBConnID)
			if rerr != nil {
				if !force {
					return fmt.Errorf("resolve DB connection for teardown: %w", rerr)
				}
				deps.Log("worktree", "warn", fmt.Sprintf("skipping DB drop for %s: %v", stack.Domain, rerr))
			} else {
				if db.IsProdEnv(conn.Env) {
					return fmt.Errorf("refusing to drop cloned database on production connection %q (env=%q)", conn.Label, conn.Env)
				}
				dropConn = conn
				dropPass = password
				dropTarget = stack.ClonedDB
				if strings.EqualFold(conn.Engine, "sqlite") {
					dropTarget = stack.ClonedDBPath
				}
				dbResolved = true
			}
		}
	}

	// Remove the linked git worktree BEFORE dropping the cloned DB so a dirty-worktree
	// refusal (when force=false) never leaves the stack pointing at a deleted database.
	if stack.WorktreePath != "" {
		if _, serr := os.Stat(stack.WorktreePath); serr == nil {
			if rerr := gitlocal.RemoveWorktree(ctx, stack.RepoPath, stack.WorktreePath, force); rerr != nil {
				return fmt.Errorf("remove git worktree: %w", rerr)
			}
		}
	}

	if hasDBToDrop {
		if dbResolved {
			if derr := db.NewManager(deps.DialSSH).DropClonedDatabase(ctx, dropConn, dropPass, dropTarget); derr != nil && !force {
				return fmt.Errorf("drop cloned database: %w", derr)
			} else if derr != nil {
				deps.Log("worktree", "warn", fmt.Sprintf("DB drop warning for %s: %v", stack.Domain, derr))
			}
		} else if stack.DBConnID == "" && stack.ClonedDBPath != "" {
			if derr := db.DropSQLiteClone(stack.ClonedDBPath, stack.SourceDB); derr != nil && !force {
				return fmt.Errorf("drop cloned SQLite DB: %w", derr)
			}
		}
	}

	api.m.removeWorktreeCertFiles(deps.Paths.CertsDir, stack.Domain)
	_ = deps.DB.DeleteRegisteredSite(stack.ID)
	if err := deps.DB.DeleteWorktreeStack(stack.ID); err != nil {
		return err
	}

	vhosts.InvalidateSitesCache()
	api.m.refreshRunningDNSDomains(deps)
	api.m.reloadNativeProxyIfRunning()
	deps.Log("worktree", "ok", fmt.Sprintf("tore down worktree stack %s", stack.Domain))
	return nil
}
