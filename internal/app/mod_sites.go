package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/phpmgr"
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
	sm := share.NewManager()
	sm.SetOnChange(func(changed share.TunnelInfo, all []share.TunnelInfo) {
		Publish(deps.Bus, "share:tunnels-changed", all)
		if deps.EventsEmit != nil {
			deps.EventsEmit("share:tunnels-changed", all)
		}
		if deps.OnServiceStateChanged != nil {
			deps.OnServiceStateChanged()
		}
		switch changed.Status {
		case "live":
			if changed.PublicURL != "" {
				deps.Log("share", "ok", fmt.Sprintf("%s tunnel live for %s: %s", changed.Provider, changed.Site, changed.PublicURL))
				if deps.Notify != nil {
					deps.Notify("dev0-alert", fmt.Sprintf("Share tunnel live: %s", changed.Site), changed.PublicURL)
				}
			} else {
				deps.Log("share", "ok", fmt.Sprintf("%s tunnel connected for %s", changed.Provider, changed.Site))
			}
		case "error":
			deps.Log("share", "err", fmt.Sprintf("%s tunnel for %s failed: %s", changed.Provider, changed.Site, changed.LastError))
		}
	})
	m.mu.Lock()
	m.deps = deps
	m.shareM = sm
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
	api.m.autoSyncWebServer(true)
	deps.Log("sites", "ok", fmt.Sprintf("registered site %s -> %s", site.Domain, site.Path))
	if deps.OnMCPResourceUpdated != nil {
		deps.OnMCPResourceUpdated("dev0://sites")
		deps.OnMCPResourceUpdated("dev0://topology")
	}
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
	api.m.autoSyncWebServer(true)
	deps.Log("sites", "info", "removed manually registered site")
	if deps.OnMCPResourceUpdated != nil {
		deps.OnMCPResourceUpdated("dev0://sites")
		deps.OnMCPResourceUpdated("dev0://topology")
	}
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
	api.m.autoSyncWebServer(true)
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
	webServer := strings.ToLower(strings.TrimSpace(cfg.Proxy.Engine))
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
	if err == nil && deps.OnMCPResourceUpdated != nil {
		deps.OnMCPResourceUpdated("dev0://sites")
	}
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
		api.m.autoSyncWebServer(true)
		deps.Log("git", "ok", fmt.Sprintf("created worktree %s", target))
		if deps.OnMCPResourceUpdated != nil {
			deps.OnMCPResourceUpdated("dev0://sites")
			deps.OnMCPResourceUpdated("dev0://topology")
		}
	}
	return target, err
}

// Share Tunnels.
func (api *SitesAPI) ListShareProviders() []string { return share.ListProviders() }

// ListShareProviderStatuses reports installation availability and install hints for share CLIs.
func (api *SitesAPI) ListShareProviderStatuses() []share.ProviderStatus {
	return share.ListProviderStatuses()
}

func (api *SitesAPI) StartShareTunnel(site, provider, localURL string) (share.TunnelInfo, error) {
	return api.StartShareWithOptions(ShareTunnelRequest{
		Site:     site,
		Provider: provider,
		LocalURL: localURL,
	})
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
