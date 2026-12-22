package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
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
