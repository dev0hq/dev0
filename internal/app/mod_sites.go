package app

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/scaffold"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// SitesModule owns site discovery, .env, TLS, hosts sync, Nginx vhosts, scaffolding, Git actions, and share tunnels.
type SitesModule struct {
	mu          sync.RWMutex
	deps        Deps
	shareM      *share.Manager
	proxyBridge *nativeProxyBridge
	api         *SitesAPI
}

// NewSitesModule constructs the Sites module.
func NewSitesModule() *SitesModule {
	m := &SitesModule{}
	m.api = &SitesAPI{m: m}
	return m
}

func (m *SitesModule) Manifest() ModuleManifest {
	return ModuleManifest{
		ID:             "sites",
		Label:          "Sites",
		Description:    "Auto-discovered .test projects, Git badges, .env, .dev0.json, watchers",
		Icon:           "sites",
		Order:          20,
		DefaultEnabled: true,
	}
}

func (m *SitesModule) Init(deps Deps) error {
	m.mu.Lock()
	m.deps = deps
	m.shareM = share.NewManager()
	m.mu.Unlock()
	_ = EnsureSitesAliasesColumn(deps.DB)
	return nil
}

func (m *SitesModule) Close() error {
	m.stopNativeProxy()
	StopSitesDNS(m)
	m.mu.Lock()
	sm := m.shareM
	m.shareM = nil
	m.mu.Unlock()
	if sm != nil {
		sm.Close()
	}
	return nil
}

func (m *SitesModule) Bootstrap(_ context.Context) any {
	sm, _, err := m.state()
	if err != nil {
		return nil
	}
	return map[string]any{
		"sites":        m.api.ListSites(),
		"shareTunnels": sm.List(),
	}
}

func (m *SitesModule) CLICommands() []CLICommand {
	return []CLICommand{
		{
			Name:    "sites",
			Summary: "List discovered local sites as JSON",
			Run: func(_ []string) (any, error) {
				return m.api.ListSites(), nil
			},
		},
		{
			Name:    "vhosts",
			Summary: "Regenerate Nginx vhost configs and reload",
			Run: func(_ []string) (any, error) {
				return m.api.SyncVhostsNow(true)
			},
		},
		m.worktreeCLICommand(),
	}
}

func (m *SitesModule) Service() application.Service { return application.NewService(m.api) }

func (m *SitesModule) state() (*share.Manager, Deps, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.shareM == nil {
		return nil, Deps{}, moduleDisabledError("sites")
	}
	return m.shareM, m.deps, nil
}

// ListSites merges auto-discovered sites with manually registered SQLite sites.
func (m *SitesModule) ListSites() []vhosts.Site {
	_, deps, err := m.state()
	if err != nil {
		return []vhosts.Site{}
	}
	cfg := deps.Config()
	sites := vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, deps.Paths.CertsDir)
	if deps.DB == nil {
		return sites
	}
	registered, rerr := deps.DB.ListRegisteredSites()
	if rerr == nil && len(registered) > 0 {
		byDomain := make(map[string]int, len(sites))
		for i, s := range sites {
			byDomain[strings.ToLower(s.Domain)] = i
		}
		for _, rs := range registered {
			domKey := strings.ToLower(rs.Domain)
			if idx, exists := byDomain[domKey]; exists {
				if sites[idx].ID != rs.ID && rs.ID != "" {
					sites[idx].ID = rs.ID
				}
				continue
			}
			if _, serr := os.Stat(rs.Path); serr != nil {
				continue
			}
			byDomain[domKey] = len(sites)
			sites = append(sites, vhosts.BuildSiteFromPath(rs.ID, rs.Domain, rs.Path, rs.Runtime, rs.ProxyPort, rs.TLSEnabled, cfg.TLD, deps.Paths.CertsDir, true))
		}
	}
	if aliasesByID := m.loadAliasesMap(deps.DB); len(aliasesByID) > 0 {
		for i := range sites {
			if len(sites[i].Aliases) == 0 {
				if aliases, ok := aliasesByID[sites[i].ID]; ok {
					sites[i].Aliases = aliases
				}
			}
		}
	}
	m.enrichSitesPHPVersionFromV3(sites)
	return sites
}

func (m *SitesModule) ListShareTunnels() []share.TunnelInfo {
	if sm, _, err := m.state(); err == nil {
		return sm.List()
	}
	return []share.TunnelInfo{}
}

func (m *SitesModule) StopShareTunnel(site string) error {
	sm, _, err := m.state()
	if err != nil {
		return err
	}
	return sm.Stop(site)
}

func (m *SitesModule) SyncHostsElevated() error {
	return m.api.SyncHostsElevated()
}

// SitesAPI exposes site management, scaffolding, local Git, and share tunnel RPC methods to Wails.
type SitesAPI struct {
	m *SitesModule
}

func (api *SitesAPI) ListSites() []vhosts.Site { return api.m.ListSites() }

func (api *SitesAPI) ListRegisteredSites() ([]store.RegisteredSite, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListRegisteredSites()
}

func (api *SitesAPI) RegisterSite(site store.RegisteredSite) (store.RegisteredSite, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.RegisteredSite{}, err
	}
	cleanDir, err := validateExistingLocalDir(site.Path)
	if err != nil {
		return store.RegisteredSite{}, fmt.Errorf("invalid site directory: %w", err)
	}
	cfg := deps.Config()
	cleanDomain := strings.ToLower(strings.TrimSpace(site.Domain))
	if err := vhosts.ValidateLocalDomain(cleanDomain, cfg.TLD); err != nil {
		return store.RegisteredSite{}, err
	}
	if site.ProxyPort < 0 || site.ProxyPort > 65535 {
		return store.RegisteredSite{}, fmt.Errorf("invalid proxy port %d", site.ProxyPort)
	}
	if strings.TrimSpace(site.ID) == "" {
		id, ierr := store.NewSecretRef("site")
		if ierr != nil {
			return store.RegisteredSite{}, ierr
		}
		site.ID = id
	}
	site.Path = cleanDir
	site.Domain = cleanDomain
	if err := deps.DB.SaveRegisteredSite(site); err != nil {
		return store.RegisteredSite{}, err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("sites", "ok", fmt.Sprintf("registered site %s -> %s", site.Domain, site.Path))
	return site, nil
}

func (api *SitesAPI) RemoveRegisteredSite(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := deps.DB.DeleteRegisteredSite(id); err != nil {
		return err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("sites", "info", "removed manually registered site")
	return nil
}

func (api *SitesAPI) ReadSiteEnv(projectDir string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(projectDir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	return vhosts.ReadEnv(clean)
}

func (api *SitesAPI) WriteSiteEnv(projectDir, content string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(projectDir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	bak, err := vhosts.WriteEnv(clean, content)
	if err == nil {
		vhosts.InvalidateSitesCache()
		deps.Log("sites", "ok", fmt.Sprintf("saved .env in %s", filepath.Base(clean)))
	}
	return bak, err
}

func (api *SitesAPI) EnableSiteTLS(domain string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cfg := deps.Config()
	var aliases []string
	for _, s := range api.ListSites() {
		if strings.EqualFold(s.Domain, domain) {
			aliases = s.Aliases
			break
		}
	}
	crt, _, err := vhosts.GenerateSiteCertWithAliases(deps.Paths.CertsDir, domain, aliases, cfg.TLD)
	if err != nil {
		return "", err
	}
	vhosts.InvalidateSitesCache()
	api.m.reloadNativeProxyIfRunning()
	deps.Log("tls", "ok", fmt.Sprintf("generated local cert for %s", domain))
	return crt, nil
}

func (api *SitesAPI) TrustLocalCA() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	cfg := deps.Config()
	ca, _, err := vhosts.EnsureLocalCA(deps.Paths.CertsDir, cfg.TLD)
	if err != nil {
		return err
	}
	return vhosts.TrustLocalCA(ca)
}

func (api *SitesAPI) PreviewHostsBlock() (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cfg := deps.Config()
	sites := api.ListSites()
	domains := vhosts.CollectSiteDomains(sites)
	existing, _ := fsutil.ReadFileCapped(vhosts.DefaultWindowsHostsPath(), 16<<20)
	return vhosts.MergeHostsBlock(string(existing), domains, cfg.BindAddress)
}

func (api *SitesAPI) SyncHostsElevated() error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	cfg := deps.Config()
	bindAddr, err := config.ValidateLoopbackBindAddress(cfg.BindAddress)
	if err != nil {
		return fmt.Errorf("invalid bindAddress: %w", err)
	}
	sites := api.ListSites()
	domains := make([]string, 0, len(sites))
	for _, d := range vhosts.CollectSiteDomains(sites) {
		if vhosts.ValidateLocalDomain(d, cfg.TLD) == nil {
			domains = append(domains, d)
		}
	}
	data, err := json.Marshal(map[string]any{"domains": domains, "bindAddress": bindAddr})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(deps.Paths.BaseDir, "hosts-sync-*.json")
	if err != nil {
		return err
	}
	payloadFile := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(payloadFile)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(payloadFile)
		return err
	}
	_ = os.Chmod(payloadFile, 0o600)
	deps.Log("hosts", "info", "requesting UAC elevation for --sync-hosts")
	if err := vhosts.RunElevatedHelper("--sync-hosts", payloadFile); err != nil {
		_ = os.Remove(payloadFile)
		return err
	}
	return nil
}

// RenderSiteNginxVhost previews the generated Nginx config routing to the site's resolved PHP port.
func (api *SitesAPI) RenderSiteNginxVhost(domain string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cfg := deps.Config()
	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	}
	for _, s := range api.ListSites() {
		if strings.EqualFold(s.Domain, domain) {
			sitePHP := ""
			if s.Manifest != nil {
				sitePHP = s.Manifest.PHPVersion
			}
			port := phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
			return vhosts.RenderNginxVhost(s, cfg.BindAddress, deps.Paths.CertsDir, port)
		}
	}
	return "", fmt.Errorf("site %q not found", domain)
}

func (api *SitesAPI) SyncVhostsNow(reload bool) (vhosts.VhostSyncResult, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return vhosts.VhostSyncResult{}, err
	}
	cfg := deps.Config()
	var versions []phpmgr.PHPVersion
	if deps.ListPHPVersions != nil {
		versions = deps.ListPHPVersions()
	}
	sites := api.ListSites()
	if renewed, rerr := vhosts.RenewExpiringSiteCerts(deps.Paths.CertsDir, sites, cfg.TLD); rerr != nil {
		deps.Log("tls", "warn", fmt.Sprintf("leaf cert auto-renewal warning: %v", rerr))
	} else if len(renewed) > 0 {
		deps.Log("tls", "ok", fmt.Sprintf("auto-renewed %d expiring TLS cert(s): %s", len(renewed), strings.Join(renewed, ", ")))
	}
	webServer := strings.ToLower(strings.TrimSpace(cfg.WebServer))
	if webServer == "" {
		webServer = strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
	}
	if webServer == "" {
		webServer = "nginx"
	}
	if isNativeProxyActive(cfg) {
		webServer = "native"
	}
	res, err := vhosts.SyncVhosts(webServer, deps.Paths.BaseDir, deps.Paths.CertsDir, cfg.BindAddress, sites, func(s vhosts.Site) int {
		sitePHP := ""
		if s.Manifest != nil {
			sitePHP = s.Manifest.PHPVersion
		}
		return phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
	})
	if err != nil {
		return res, err
	}
	if webServer == "native" {
		ctx := deps.StopCtx
		if ctx == nil {
			ctx = context.Background()
		}
		if own := DaemonOwnershipConfigFromConfig(cfg.Daemon); cfg.Daemon.Enabled && own.OwnProxy {
			if st, dErr := ReloadDaemonProxy(ctx, ""); dErr == nil && st.Owned {
				res.Validated, res.Reloaded, res.SitesCount = true, st.Running, st.Routes
				deps.Log("vhosts", "ok", fmt.Sprintf("reloaded %d dev0d-owned proxy route(s) (running=%v)", res.SitesCount, res.Reloaded))
				return res, nil
			}
		}
		st, pErr := api.m.syncNativeProxy(ctx, reload)
		if pErr != nil {
			res.Validated = false
			res.Reloaded = false
			res.TestOutput = pErr.Error()
			return res, pErr
		}
		res.Validated = true
		res.Reloaded = st.Running
		res.SitesCount = st.RouteCount
		deps.Log("vhosts", "ok", fmt.Sprintf("synced %d native proxy route(s) (running=%v)", res.SitesCount, st.Running))
	} else if webServer == "nginx" {
		nginxExe := ""
		if deps.RuntimeBinPaths != nil {
			for _, bin := range deps.RuntimeBinPaths() {
				base := strings.ToLower(filepath.Base(bin))
				if base == "nginx.exe" || base == "nginx" {
					nginxExe = bin
					break
				}
			}
		}
		res.Validated, res.Reloaded, res.TestOutput = vhosts.ValidateAndReloadNginx(nginxExe, res.NginxDir, reload)
		level := "ok"
		if nginxExe != "" && !res.Validated {
			level = "warn"
		}
		deps.Log("vhosts", level, fmt.Sprintf("wrote %d vhosts (valid=%v reloaded=%v)", res.SitesCount, res.Validated, res.Reloaded))
	} else {
		deps.Log("vhosts", "ok", fmt.Sprintf("wrote %d %s vhosts", res.SitesCount, webServer))
	}
	return res, nil
}

func (api *SitesAPI) CreateSiteScaffold(name, templateKind string) (vhosts.Site, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return vhosts.Site{}, err
	}
	cfg := deps.Config()
	if len(cfg.WWWRoots) == 0 {
		return vhosts.Site{}, fmt.Errorf("configure at least one project root in Settings")
	}
	clean, err := scaffold.ValidateName(name)
	if err != nil {
		return vhosts.Site{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(templateKind))
	switch kind {
	case "php", "laravel", "go", "node", "static", "":
		if kind == "" {
			kind = "static"
		}
	default:
		return vhosts.Site{}, fmt.Errorf("unsupported template %q", templateKind)
	}
	root := cfg.WWWRoots[0]
	dir := filepath.Join(root, clean)
	if ok, err := isPathWithin(root, dir); err != nil || !ok {
		return vhosts.Site{}, fmt.Errorf("project path escapes configured root")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return vhosts.Site{}, err
	}
	escaped := html.EscapeString(clean)
	switch kind {
	case "php", "laravel":
		if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
			return vhosts.Site{}, err
		}
		phpBody := fmt.Sprintf("<?php echo '<h1>%s</h1>';", escaped)
		if err := os.WriteFile(filepath.Join(dir, "public", "index.php"), []byte(phpBody), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	case "go":
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module "+clean+"\n\ngo 1.25\n"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	default:
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><h1>"+escaped+"</h1>"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	}
	tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TLD)), ".")
	if tld == "" {
		tld = "test"
	}
	manifest := config.WorkspaceManifestV4{
		SchemaVersion: config.WorkspaceSchemaVersionV4,
		Name:          clean,
		Domain:        strings.ToLower(clean) + "." + tld,
		Runtime:       kind,
		Services:      []string{"nginx"},
	}
	if kind == "php" || kind == "laravel" {
		manifest.Runtime = "php"
		manifest.DocRoot = "public"
		manifest.Services = []string{"nginx", "php"}
	}
	if err := manifest.Validate(); err != nil {
		return vhosts.Site{}, fmt.Errorf("validate .dev0.json: %w", err)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return vhosts.Site{}, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := fsutil.WriteAtomicTemp(dir, ".dev0.json.tmp-*", filepath.Join(dir, ".dev0.json"), manifestBytes, 0o644); err != nil {
		return vhosts.Site{}, err
	}
	vhosts.InvalidateSitesCache()
	deps.Log("sites", "ok", fmt.Sprintf("scaffolded %s (%s)", clean, kind))
	for _, s := range api.ListSites() {
		if s.Path == dir {
			return s, nil
		}
	}
	return vhosts.Site{Name: clean, Path: dir, Domain: clean + "." + cfg.TLD}, nil
}

// QuickCreateApp scaffolds a project (PHP/Laravel/WordPress/Vite/Go/Static), optionally creates DB and TLS cert.
func (api *SitesAPI) QuickCreateApp(req scaffold.Request) (scaffold.Result, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return scaffold.Result{}, err
	}
	cfg := deps.Config()
	if strings.TrimSpace(req.WWWRoot) == "" {
		if len(cfg.WWWRoots) == 0 {
			return scaffold.Result{}, fmt.Errorf("configure at least one project root in Settings")
		}
		req.WWWRoot = cfg.WWWRoots[0]
	} else {
		cleanRoot, err := validateDirInRoots(req.WWWRoot, cfg.WWWRoots)
		if err != nil {
			return scaffold.Result{}, err
		}
		req.WWWRoot = cleanRoot
	}
	if strings.TrimSpace(req.TLD) == "" {
		req.TLD = cfg.TLD
	}
	phpExe := ""
	if deps.ListPHPVersions != nil {
		for _, v := range deps.ListPHPVersions() {
			if req.PHPVersion != "" && v.Version == req.PHPVersion {
				phpExe = v.PHPExe
				break
			}
			if phpExe == "" && (cfg.ActivePHP == "" || v.Version == cfg.ActivePHP) {
				phpExe = v.PHPExe
			}
		}
	}
	res, err := scaffold.Create(req, phpExe)
	if err != nil {
		return scaffold.Result{}, err
	}
	if req.EnableTLS {
		if _, _, tlsErr := vhosts.GenerateSiteCert(deps.Paths.CertsDir, res.Domain, req.TLD); tlsErr != nil {
			res.Notes = strings.TrimSpace(res.Notes + "; TLS cert error: " + tlsErr.Error())
		}
	}
	if req.CreateDB && res.DBName != "" {
		if strings.EqualFold(req.DBEngine, "sqlite") || req.DBEngine == "" {
			dbPath := filepath.Join(res.Dir, res.DBName+".sqlite")
			if f, ferr := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o644); ferr == nil {
				_ = f.Close()
				if deps.SaveDBConnection != nil {
					if _, dErr := deps.SaveDBConnection(store.DBConnection{
						Label:    res.Name,
						Engine:   "sqlite",
						FilePath: dbPath,
						Env:      "local",
					}, ""); dErr != nil {
						res.Notes = strings.TrimSpace(res.Notes + "; DB registration skipped: " + dErr.Error())
					}
				}
			}
		} else if deps.CreateDatabase != nil {
			if conns, cerr := deps.DB.ListDBConnections(); cerr == nil {
				for _, c := range conns {
					if strings.EqualFold(c.Engine, req.DBEngine) && !c.ReadOnly && c.Env == "local" {
						pw := ""
						if c.SecretRef != "" {
							pw, _ = deps.Secrets.Get(c.SecretRef)
						}
						if dErr := deps.CreateDatabase(c, pw, res.DBName); dErr != nil {
							res.Notes = strings.TrimSpace(res.Notes + "; DB create failed: " + dErr.Error())
						} else {
							res.Notes = strings.TrimSpace(res.Notes + "; created DB " + res.DBName)
						}
						break
					}
				}
			}
		}
	}
	vhosts.InvalidateSitesCache()
	deps.Log("sites", "ok", fmt.Sprintf("quick-created %s (%s)", res.Domain, req.Template))
	return res, nil
}

// Local Git actions & worktrees.
func (api *SitesAPI) GitDiff(dir string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(dir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.Diff(clean)
}

func (api *SitesAPI) GitBranches(dir string) ([]string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	clean, err := validateDirInRoots(dir, deps.Config().WWWRoots)
	if err != nil {
		return nil, err
	}
	return gitlocal.ListBranches(clean)
}

func (api *SitesAPI) GitCheckout(dir, branch string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(dir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	out, err := gitlocal.Checkout(clean, branch)
	vhosts.InvalidateSitesCache()
	return out, err
}

func (api *SitesAPI) GitPull(dir string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(dir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	out, err := gitlocal.Pull(clean)
	vhosts.InvalidateSitesCache()
	return out, err
}

func (api *SitesAPI) GitStash(dir, action string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	clean, err := validateDirInRoots(dir, deps.Config().WWWRoots)
	if err != nil {
		return "", err
	}
	out, err := gitlocal.Stash(clean, action)
	vhosts.InvalidateSitesCache()
	return out, err
}

func (api *SitesAPI) GitCreateWorktree(repoDir, branch string) (string, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return "", err
	}
	cfg := deps.Config()
	if len(cfg.WWWRoots) == 0 {
		return "", fmt.Errorf("configure a project root in Settings first")
	}
	clean, err := validateDirInRoots(repoDir, cfg.WWWRoots)
	if err != nil {
		return "", err
	}
	target, err := gitlocal.AddWorktree(clean, branch, cfg.WWWRoots[0])
	if err == nil {
		vhosts.InvalidateSitesCache()
		deps.Log("git", "ok", fmt.Sprintf("created worktree %s", target))
	}
	return target, err
}

// Share Tunnels.
func (api *SitesAPI) ListShareProviders() []string { return share.ListProviders() }

func (api *SitesAPI) StartShareTunnel(site, provider, localURL string) (share.TunnelInfo, error) {
	sm, deps, err := api.m.state()
	if err != nil {
		return share.TunnelInfo{}, err
	}
	tld := deps.Config().TLD
	if err := share.ValidateLocalURL(localURL, tld); err != nil {
		return share.TunnelInfo{}, err
	}
	info, err := sm.Start(site, provider, localURL, tld)
	if err == nil {
		deps.Log("share", "ok", fmt.Sprintf("started %s tunnel for %s", provider, site))
		if deps.Notify != nil {
			deps.Notify("dev0-alert", fmt.Sprintf("Share tunnel live: %s", site), info.PublicURL)
		}
		if deps.OnServiceStateChanged != nil {
			deps.OnServiceStateChanged()
		}
	}
	return info, err
}

func (api *SitesAPI) StopShareTunnel(site string) error {
	sm, deps, err := api.m.state()
	if err != nil {
		return err
	}
	err = sm.Stop(site)
	if err == nil && deps.OnServiceStateChanged != nil {
		deps.OnServiceStateChanged()
	}
	return err
}

func (api *SitesAPI) ListShareTunnels() []share.TunnelInfo { return api.m.ListShareTunnels() }

// ListSiteTasks auto-discovers runnable npm, composer, make, taskfile, and artisan tasks inside sitePath.
func (api *SitesAPI) ListSiteTasks(sitePath string) ([]vhosts.ProjectTask, error) {
	if _, _, err := api.m.state(); err != nil {
		return nil, err
	}
	clean, err := canonicalPath(sitePath)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("site path is not an accessible directory")
	}
	return vhosts.DiscoverProjectTasks(clean), nil
}
