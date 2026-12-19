package app

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/gitlocal"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/scaffold"
	"github.com/dev0hq/dev0/internal/share"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func (a *App) ListSites() []vhosts.Site {
	cfg := a.getConfig()
	return vhosts.DiscoverSites(cfg.WWWRoots, cfg.TLD, a.paths.CertsDir)
}

func (a *App) ReadSiteEnv(projectDir string) (string, error) {
	clean, err := validateDirInRoots(projectDir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return vhosts.ReadEnv(clean)
}

func (a *App) WriteSiteEnv(projectDir, content string) (string, error) {
	clean, err := validateDirInRoots(projectDir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	bak, err := vhosts.WriteEnv(clean, content)
	if err == nil {
		a.logBuf.Append("sites", "ok", fmt.Sprintf("saved .env in %s", filepath.Base(clean)))
	}
	return bak, err
}

func (a *App) EnableSiteTLS(domain string) (string, error) {
	cfg := a.getConfig()
	crt, _, err := vhosts.GenerateSiteCert(a.paths.CertsDir, domain, cfg.TLD)
	if err != nil {
		return "", err
	}
	a.logBuf.Append("tls", "ok", fmt.Sprintf("generated local cert for %s", domain))
	return crt, nil
}

func (a *App) TrustLocalCA() error {
	cfg := a.getConfig()
	ca, _, err := vhosts.EnsureLocalCA(a.paths.CertsDir, cfg.TLD)
	if err != nil {
		return err
	}
	return vhosts.TrustLocalCA(ca)
}

func (a *App) PreviewHostsBlock() (string, error) {
	cfg := a.getConfig()
	sites := a.ListSites()
	domains := make([]string, 0, len(sites))
	for _, s := range sites {
		domains = append(domains, s.Domain)
	}
	existing, _ := fsutil.ReadFileCapped(vhosts.DefaultWindowsHostsPath(), 16<<20)
	return vhosts.MergeHostsBlock(string(existing), domains, cfg.BindAddress)
}

func (a *App) SyncHostsElevated() error {
	cfg := a.getConfig()
	bindAddr, err := config.ValidateLoopbackBindAddress(cfg.BindAddress)
	if err != nil {
		return fmt.Errorf("invalid bindAddress: %w", err)
	}
	sites := a.ListSites()
	domains := make([]string, 0, len(sites))
	for _, s := range sites {
		if vhosts.ValidateLocalDomain(s.Domain, cfg.TLD) == nil {
			domains = append(domains, s.Domain)
		}
	}
	data, err := json.Marshal(map[string]any{"domains": domains, "bindAddress": bindAddr})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(a.paths.BaseDir, "hosts-sync-*.json")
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
	a.logBuf.Append("hosts", "info", "requesting UAC elevation for --sync-hosts")
	if err := vhosts.RunElevatedHelper("--sync-hosts", payloadFile); err != nil {
		_ = os.Remove(payloadFile)
		return err
	}
	return nil
}

// RenderSiteNginxVhost previews the generated Nginx config routing to the site's resolved PHP port.
func (a *App) RenderSiteNginxVhost(domain string) (string, error) {
	cfg := a.getConfig()
	versions := a.ListPHPVersions()
	for _, s := range a.ListSites() {
		if strings.EqualFold(s.Domain, domain) {
			sitePHP := ""
			if s.Manifest != nil {
				sitePHP = s.Manifest.PHPVersion
			}
			port := phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
			return vhosts.RenderNginxVhost(s, cfg.BindAddress, a.paths.CertsDir, port)
		}
	}
	return "", fmt.Errorf("site %q not found", domain)
}

func (a *App) SyncVhostsNow(reload bool) (vhosts.VhostSyncResult, error) {
	cfg := a.getConfig()
	versions := a.ListPHPVersions()
	sites := a.ListSites()
	res, err := vhosts.SyncNginxVhosts(a.paths.BaseDir, a.paths.CertsDir, cfg.BindAddress, sites, func(s vhosts.Site) int {
		sitePHP := ""
		if s.Manifest != nil {
			sitePHP = s.Manifest.PHPVersion
		}
		return phpmgr.ResolvePort(versions, cfg.ActivePHP, sitePHP, 9000)
	})
	if err != nil {
		return res, err
	}
	nginxExe := ""
	for _, bin := range a.svcMgr.BinaryPaths() {
		base := strings.ToLower(filepath.Base(bin))
		if base == "nginx.exe" || base == "nginx" {
			nginxExe = bin
			break
		}
	}
	res.Validated, res.Reloaded, res.TestOutput = vhosts.ValidateAndReloadNginx(nginxExe, res.NginxDir, reload)
	level := "ok"
	if nginxExe != "" && !res.Validated {
		level = "warn"
	}
	a.logBuf.Append("vhosts", level, fmt.Sprintf("wrote %d vhosts (valid=%v reloaded=%v)", res.SitesCount, res.Validated, res.Reloaded))
	return res, nil
}

func (a *App) CreateSiteScaffold(name, templateKind string) (vhosts.Site, error) {
	cfg := a.getConfig()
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
	manifestBytes, err := json.MarshalIndent(map[string]any{
		"name":     clean,
		"runtime":  kind,
		"services": []string{"nginx"},
	}, "", "  ")
	if err != nil {
		return vhosts.Site{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, ".dev0.json"), manifestBytes, 0o644); err != nil {
		return vhosts.Site{}, err
	}
	a.logBuf.Append("sites", "ok", fmt.Sprintf("scaffolded %s (%s)", clean, kind))
	for _, s := range a.ListSites() {
		if s.Path == dir {
			return s, nil
		}
	}
	return vhosts.Site{Name: clean, Path: dir, Domain: clean + "." + cfg.TLD}, nil
}

// QuickCreateApp scaffolds a project (PHP/Laravel/WordPress/Vite/Go/Static), optionally creates DB and TLS cert.
func (a *App) QuickCreateApp(req scaffold.Request) (scaffold.Result, error) {
	cfg := a.getConfig()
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
	for _, v := range a.ListPHPVersions() {
		if req.PHPVersion != "" && v.Version == req.PHPVersion {
			phpExe = v.PHPExe
			break
		}
		if phpExe == "" && (cfg.ActivePHP == "" || v.Version == cfg.ActivePHP) {
			phpExe = v.PHPExe
		}
	}
	res, err := scaffold.Create(req, phpExe)
	if err != nil {
		return scaffold.Result{}, err
	}
	if req.EnableTLS {
		if _, _, tlsErr := vhosts.GenerateSiteCert(a.paths.CertsDir, res.Domain, req.TLD); tlsErr != nil {
			res.Notes = strings.TrimSpace(res.Notes + "; TLS cert error: " + tlsErr.Error())
		}
	}
	if req.CreateDB && res.DBName != "" {
		if strings.EqualFold(req.DBEngine, "sqlite") || req.DBEngine == "" {
			dbPath := filepath.Join(res.Dir, res.DBName+".sqlite")
			if f, ferr := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o644); ferr == nil {
				_ = f.Close()
				_, _ = a.SaveDBConnection(store.DBConnection{
					Label:    res.Name,
					Engine:   "sqlite",
					FilePath: dbPath,
					Env:      "local",
				}, "")
			}
		} else {
			if conns, cerr := a.db.ListDBConnections(); cerr == nil {
				for _, c := range conns {
					if strings.EqualFold(c.Engine, req.DBEngine) && !c.ReadOnly && c.Env == "local" {
						pw := ""
						if c.SecretRef != "" {
							pw, _ = a.secrets.Get(c.SecretRef)
						}
						if dErr := a.sqlMgr.CreateDatabase(c, pw, res.DBName); dErr != nil {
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
	a.logBuf.Append("sites", "ok", fmt.Sprintf("quick-created %s (%s)", res.Domain, req.Template))
	return res, nil
}

// Local Git actions & worktrees.
func (a *App) GitDiff(dir string) (string, error) {
	clean, err := validateDirInRoots(dir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.Diff(clean)
}

func (a *App) GitBranches(dir string) ([]string, error) {
	clean, err := validateDirInRoots(dir, a.getConfig().WWWRoots)
	if err != nil {
		return nil, err
	}
	return gitlocal.ListBranches(clean)
}

func (a *App) GitCheckout(dir, branch string) (string, error) {
	clean, err := validateDirInRoots(dir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.Checkout(clean, branch)
}

func (a *App) GitPull(dir string) (string, error) {
	clean, err := validateDirInRoots(dir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.Pull(clean)
}

func (a *App) GitStash(dir, action string) (string, error) {
	clean, err := validateDirInRoots(dir, a.getConfig().WWWRoots)
	if err != nil {
		return "", err
	}
	return gitlocal.Stash(clean, action)
}

func (a *App) GitCreateWorktree(repoDir, branch string) (string, error) {
	cfg := a.getConfig()
	if len(cfg.WWWRoots) == 0 {
		return "", fmt.Errorf("configure a project root in Settings first")
	}
	clean, err := validateDirInRoots(repoDir, cfg.WWWRoots)
	if err != nil {
		return "", err
	}
	target, err := gitlocal.AddWorktree(clean, branch, cfg.WWWRoots[0])
	if err == nil {
		a.logBuf.Append("git", "ok", fmt.Sprintf("created worktree %s", target))
	}
	return target, err
}

// Share Tunnels.
func (a *App) ListShareProviders() []string { return share.ListProviders() }

func (a *App) StartShareTunnel(site, provider, localURL string) (share.TunnelInfo, error) {
	if err := share.ValidateLocalURL(localURL, a.getConfig().TLD); err != nil {
		return share.TunnelInfo{}, err
	}
	info, err := a.shareM.Start(site, provider, localURL)
	if err == nil {
		a.logBuf.Append("share", "ok", fmt.Sprintf("started %s tunnel for %s", provider, site))
	}
	return info, err
}

func (a *App) StopShareTunnel(site string) error  { return a.shareM.Stop(site) }
func (a *App) ListShareTunnels() []share.TunnelInfo { return a.shareM.List() }
