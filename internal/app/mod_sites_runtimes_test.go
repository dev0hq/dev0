package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func TestSitesSetPHPVersionAndDiscoveredAliases(t *testing.T) {
	base := t.TempDir()
	wwwRoot := filepath.Join(base, "www")
	siteDir := filepath.Join(wwwRoot, "shop")
	if err := os.MkdirAll(filepath.Join(siteDir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "public", "index.php"), []byte("<?php echo 'ok';"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(base, "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	paths := config.Paths{BaseDir: base, CertsDir: filepath.Join(base, "certs")}
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:  paths,
		DB:     db,
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
	}); err != nil {
		t.Fatalf("SitesModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	vhosts.InvalidateSitesCache()
	sites := mod.api.ListSites()
	if len(sites) != 1 || sites[0].Domain != "shop.test" {
		t.Fatalf("unexpected discovered sites: %+v", sites)
	}

	// Pin PHP version for auto-discovered site without pre-existing .dev0.json.
	if err := mod.api.SetSitePHPVersion(siteDir, "8.3"); err != nil {
		t.Fatalf("SetSitePHPVersion(8.3): %v", err)
	}
	ws, _, err := config.LoadWorkspaceManifest(siteDir)
	if err != nil || ws == nil || ws.Runtimes.PHP != "8.3" {
		t.Fatalf("expected valid v3 .dev0.json with runtimes.php=8.3, got ws=%+v err=%v", ws, err)
	}
	sites = mod.api.ListSites()
	if sites[0].Manifest == nil || sites[0].Manifest.PHPVersion != "8.3" {
		t.Fatalf("expected ListSites to reflect phpVersion=8.3, got %+v", sites[0].Manifest)
	}

	// Reject invalid version and outside-root path.
	if err := mod.api.SetSitePHPVersion(siteDir, "bad;ver"); err == nil {
		t.Fatal("expected error for invalid PHP version")
	}
	if err := mod.api.SetSitePHPVersion(t.TempDir(), "8.3"); err == nil {
		t.Fatal("expected error for path outside WWWRoots")
	}

	// Clear PHP override.
	if err := mod.api.SetSitePHPVersion(siteDir, ""); err != nil {
		t.Fatalf("clear SetSitePHPVersion: %v", err)
	}
	ws, _, err = config.LoadWorkspaceManifest(siteDir)
	if err != nil || ws == nil || ws.Runtimes.PHP != "" {
		t.Fatalf("expected cleared runtimes.php, got ws=%+v err=%v", ws, err)
	}

	// Get/Set aliases on an auto-discovered (non-manual) site.
	aliases, err := mod.api.GetSiteAliases(sites[0].ID)
	if err != nil || len(aliases) != 0 {
		t.Fatalf("initial GetSiteAliases: aliases=%v err=%v", aliases, err)
	}
	if err := mod.api.SetSiteAliases(sites[0].ID, []string{"api.shop.test", "admin.shop.test"}); err != nil {
		t.Fatalf("SetSiteAliases: %v", err)
	}
	gotAliases, err := mod.api.GetSiteAliases(sites[0].ID)
	if err != nil {
		t.Fatalf("GetSiteAliases after set: %v", err)
	}
	wantAliases := []string{"api.shop.test", "admin.shop.test"}
	if !reflect.DeepEqual(gotAliases, wantAliases) {
		t.Fatalf("aliases = %v, want %v", gotAliases, wantAliases)
	}
	// ListSites must include the aliases and preserve manual=false for auto-discovered site.
	sites = mod.api.ListSites()
	if len(sites) != 1 || sites[0].Manual || !reflect.DeepEqual(sites[0].Aliases, wantAliases) {
		t.Fatalf("unexpected sites after SetSiteAliases: %+v", sites)
	}
}

func TestSitesAutoSyncNginxVhostsOnMutations(t *testing.T) {
	base := t.TempDir()
	wwwRoot := filepath.Join(base, "www")
	siteDir := filepath.Join(wwwRoot, "leap")
	if err := os.MkdirAll(filepath.Join(siteDir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "public", "index.php"), []byte("<?php echo 'ok';"), 0o644); err != nil {
		t.Fatal(err)
	}

	db, err := store.Open(filepath.Join(base, "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	paths := config.Paths{BaseDir: base, CertsDir: filepath.Join(base, "certs")}
	cfg := config.Defaults(paths)
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	cfg.BindAddress = "127.0.0.1"
	cfg.Proxy.Engine = "nginx"

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:  paths,
		DB:     db,
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
		ListPHPVersions: func() []phpmgr.PHPVersion {
			return []phpmgr.PHPVersion{
				{Version: "8.4", Port: 9000},
				{Version: "8.3", Port: 9083},
			}
		},
	}); err != nil {
		t.Fatalf("SitesModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	vhosts.InvalidateSitesCache()
	sites := mod.api.ListSites()
	if len(sites) != 1 {
		t.Fatalf("expected 1 site, got %d", len(sites))
	}
	vhostPath := filepath.Join(base, "conf", "nginx", "sites-enabled", "leap.test.conf")
	defaultPath := filepath.Join(base, "conf", "nginx", "sites-enabled", "_00-default.conf")

	// 1. EnableSiteTLS auto-writes 443 ssl vhost AND 443 default_server catch-all.
	if _, err := mod.api.EnableSiteTLS("leap.test"); err != nil {
		t.Fatalf("EnableSiteTLS: %v", err)
	}
	raw, err := os.ReadFile(vhostPath)
	if err != nil || !strings.Contains(string(raw), "listen 127.0.0.1:443 ssl;") {
		t.Fatalf("expected TLS vhost auto-written, err=%v got:\n%s", err, string(raw))
	}
	defRaw, err := os.ReadFile(defaultPath)
	if err != nil || !strings.Contains(string(defRaw), "ssl_reject_handshake on;") {
		t.Fatalf("expected _00-default.conf with ssl_reject_handshake, err=%v got:\n%s", err, string(defRaw))
	}

	// 2. SetSiteAliases auto-updates server_name in leap.test.conf.
	if err := mod.api.SetSiteAliases(sites[0].ID, []string{"accounts.leap.test", "admin.leap.test"}); err != nil {
		t.Fatalf("SetSiteAliases: %v", err)
	}
	raw, err = os.ReadFile(vhostPath)
	if err != nil || !strings.Contains(string(raw), "server_name leap.test accounts.leap.test admin.leap.test;") {
		t.Fatalf("expected aliases auto-written in server_name, err=%v got:\n%s", err, string(raw))
	}

	// 3. SetSitePHPVersion auto-updates fastcgi_pass in leap.test.conf.
	if err := mod.api.SetSitePHPVersion(siteDir, "8.3"); err != nil {
		t.Fatalf("SetSitePHPVersion: %v", err)
	}
	raw, err = os.ReadFile(vhostPath)
	if err != nil || !strings.Contains(string(raw), "fastcgi_pass 127.0.0.1:9083;") {
		t.Fatalf("expected PHP pool port 9083 auto-written, err=%v got:\n%s", err, string(raw))
	}
}
