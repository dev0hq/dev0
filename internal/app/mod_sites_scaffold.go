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
	"github.com/dev0hq/dev0/internal/scaffold"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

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
		pubDir := filepath.Join(dir, "public")
		if err := os.MkdirAll(pubDir, 0o755); err != nil {
			return vhosts.Site{}, err
		}
		phpBody := fmt.Sprintf("<?php echo '<h1>%s</h1>';", escaped)
		if err := fsutil.WriteAtomicTemp(pubDir, "index.php.tmp-*", filepath.Join(pubDir, "index.php"), []byte(phpBody), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	case "go":
		if err := fsutil.WriteAtomicTemp(dir, "go.mod.tmp-*", filepath.Join(dir, "go.mod"), []byte("module "+clean+"\n\ngo 1.25\n"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
		if err := fsutil.WriteAtomicTemp(dir, "main.go.tmp-*", filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	default:
		if err := fsutil.WriteAtomicTemp(dir, "index.html.tmp-*", filepath.Join(dir, "index.html"), []byte("<!doctype html><h1>"+escaped+"</h1>"), 0o644); err != nil {
			return vhosts.Site{}, err
		}
	}
	tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cfg.TLD)), ".")
	if tld == "" {
		tld = "test"
	}
	manifest := config.WorkspaceManifestV8{
		SchemaVersion: config.WorkspaceSchemaVersionV8,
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
	api.m.autoSyncWebServer(true)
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
			if f, ferr := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); ferr == nil {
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
	api.m.autoSyncWebServer(true)
	deps.Log("sites", "ok", fmt.Sprintf("quick-created %s (%s)", res.Domain, req.Template))
	return res, nil
}
