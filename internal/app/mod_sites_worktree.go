package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
	"github.com/dev0hq/dev0/internal/workspace"
)

// WorktreeStackRequest configures ProvisionWorktreeStack.
type WorktreeStackRequest struct {
	Site         string `json:"site"`                   // site ID, domain, or name
	Branch       string `json:"branch"`                 // git branch name
	CloneDB      bool   `json:"cloneDb,omitempty"`      // opt-in isolated database clone
	DBConnID     string `json:"dbConnId,omitempty"`     // optional saved DB connection ID
	EnableTLS    bool   `json:"enableTls,omitempty"`    // generate leaf TLS cert (inherits parent site TLS if enabled)
	RedisPrefix  string `json:"redisPrefix,omitempty"`  // optional REDIS_PREFIX override
	RedisConnID  string `json:"redisConnId,omitempty"`  // optional saved Redis connection ID for cleanup
	ConfirmProd  bool   `json:"confirmProd,omitempty"`  // explicit confirmation for prod-tagged ops
	RunHooks     bool   `json:"runHooks,omitempty"`     // run SHA-256 trusted postCreate template hooks
	SkipTemplate bool   `json:"skipTemplate,omitempty"` // ignore .dev0.json worktree template defaults
}

const (
	maxWorktreeSlugLen = 50
	maxDBIdentLen      = 63
	worktreeOpTimeout  = 2 * time.Minute
)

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
			wwwRoot = matchingWWWRootFor(cleanSitePath, cfg.WWWRoots)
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
	var tpl *config.WorkspaceWorktreeTemplateV7
	if !req.SkipTemplate {
		tpl = loadWorktreeTemplate(parent.Path)
		if tpl != nil {
			if !req.CloneDB && tpl.CloneDB {
				req.CloneDB = true
			}
			if strings.TrimSpace(req.RedisPrefix) == "" && strings.TrimSpace(tpl.RedisPrefix) != "" {
				req.RedisPrefix = expandWorktreeRedisPrefix(tpl.RedisPrefix, slug)
			}
		}
	}
	if !req.CloneDB && cfg.Worktrees.AutoCloneDB {
		req.CloneDB = true
	}

	// Enforce configured maxActive limit before provisioning a new stack.
	existing, existingOK, _ := deps.DB.GetWorktreeStackBySiteAndBranch(parent.Domain, slug)
	if !existingOK && cfg.Worktrees.MaxActive > 0 {
		if activeStacks, lerr := deps.DB.ListWorktreeStacks(""); lerr == nil && len(activeStacks) >= cfg.Worktrees.MaxActive {
			return store.WorktreeStack{}, fmt.Errorf("worktree stack limit reached (%d/%d active)", len(activeStacks), cfg.Worktrees.MaxActive)
		}
	}

	var stackDomain string
	wwwRoot, stackDomain, err = resolveWorktreeBaseDirAndDomain(cfg, tpl, parent.Domain, slug, wwwRoot)
	if err != nil {
		return store.WorktreeStack{}, err
	}

	// Reuse existing stack ID when re-provisioning the same site+branch so unique constraints hold.
	stackID := ""
	if existingOK {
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

	var createdCert bool
	rollbackAll := func() {
		if createdCert {
			api.m.removeWorktreeCertFiles(deps.Paths.CertsDir, stackDomain)
		}
		rollbackClone()
		rollbackWorktree()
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
			rollbackAll()
			return store.WorktreeStack{}, fmt.Errorf("certs directory unavailable")
		}
		crt, key, created, terr := vhosts.EnsureSiteCert(deps.Paths.CertsDir, stackDomain, nil, cfg.TLD)
		if terr != nil {
			rollbackAll()
			return store.WorktreeStack{}, fmt.Errorf("provision TLS cert: %w", terr)
		}
		createdCert = created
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
				rollbackAll()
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
		rollbackAll()
		return store.WorktreeStack{}, fmt.Errorf("rewrite worktree .env: %w", err)
	}
	if tpl != nil && len(tpl.EnvOverrides) > 0 {
		if st, terr := workspace.NewTrustStore(&sqliteTrustBackend{db: deps.DB.SQL()}).Verify(parent.Path); terr == nil && st.Trusted {
			if curEnv, rerr := vhosts.ReadEnv(wtPath); rerr == nil {
				if _, werr := vhosts.WriteEnv(wtPath, applyWorktreeEnvOverrides(curEnv, tpl.EnvOverrides)); werr != nil {
					rollbackAll()
					return store.WorktreeStack{}, fmt.Errorf("apply worktree template envOverrides: %w", werr)
				}
			}
		} else {
			deps.Log("worktree", "warn", fmt.Sprintf("skipped untrusted .dev0.json envOverrides for %s", stackDomain))
		}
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
		rollbackAll()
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
		rollbackAll()
		return store.WorktreeStack{}, fmt.Errorf("register worktree site: %w", err)
	}
	if err := deps.DB.SaveWorktreeStack(stack); err != nil {
		_ = deps.DB.DeleteRegisteredSite(stack.ID)
		rollbackAll()
		return store.WorktreeStack{}, fmt.Errorf("save worktree stack: %w", err)
	}

	vhosts.InvalidateSitesCache()
	api.m.refreshRunningDNSDomains(deps)
	api.m.reloadNativeProxyIfRunning()
	if req.RunHooks && tpl != nil && len(tpl.PostCreate) > 0 {
		if herr := runTrustedWorktreeHooks(deps, parent.Path, wtPath, "postCreate", tpl.PostCreate); herr != nil {
			return stack, herr
		}
	}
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
	return api.TeardownWorktreeStackWithOptions(stackID, force, false, false, "")
}

// TeardownWorktreeStackWithOptions extends teardown with SHA-256 trusted preTeardown hooks
// and optional Redis prefix cleanup gated by Safe Mode and db.IsProdEnv confirmProd.
func (api *SitesAPI) TeardownWorktreeStackWithOptions(stackID string, force, confirmProd, runHooks bool, redisConnID string) error {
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
				if db.IsProdEnv(conn.Env) && !confirmProd {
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

	// Run SHA-256 trusted preTeardown hooks before removing the worktree directory.
	if runHooks {
		if tpl := loadWorktreeTemplate(stack.RepoPath); tpl != nil && len(tpl.PreTeardown) > 0 {
			if herr := runTrustedWorktreeHooks(deps, stack.RepoPath, stack.WorktreePath, "preTeardown", tpl.PreTeardown); herr != nil {
				return herr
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
			if db.IsProdEnv(dropConn.Env) && !confirmProd {
				return fmt.Errorf("refusing to drop cloned database on production connection %q (env=%q)", dropConn.Label, dropConn.Env)
			}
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

	if strings.TrimSpace(stack.RedisPrefix) != "" && strings.TrimSpace(redisConnID) != "" {
		if deleted, rerr := cleanupWorktreeRedisPrefix(deps, redisConnID, stack.RedisPrefix, confirmProd); rerr != nil {
			return fmt.Errorf("cleanup redis prefix %q: %w", stack.RedisPrefix, rerr)
		} else if deleted > 0 {
			deps.Log("worktree", "ok", fmt.Sprintf("cleaned %d Redis key(s) with prefix %q", deleted, stack.RedisPrefix))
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
