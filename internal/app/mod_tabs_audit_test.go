package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
)

func TestServicesSetPortOverridePropagatesSaveError(t *testing.T) {
	dir := t.TempDir()
	m := NewServicesModule()
	wantErr := errors.New("disk full")
	err := m.Init(Deps{
		Paths: config.Paths{
			BaseDir:     dir,
			ServicesDir: filepath.Join(dir, "services.d"),
			LogsDir:     filepath.Join(dir, "logs"),
			RuntimesDir: filepath.Join(dir, "runtimes"),
		},
		Config: func() config.Config {
			return config.Config{BindAddress: "127.0.0.1", ServicePorts: map[string]int{}}
		},
		SaveConfig: func(cfg config.Config) (config.Config, error) {
			return cfg, wantErr
		},
		Log: func(string, string, string) {},
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	_, err = m.api.SetServicePort("nginx", 8088)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected SaveConfig error %v, got %v", wantErr, err)
	}
}

func TestServicesStartPHPPoolRejectsEmptyVersion(t *testing.T) {
	dir := t.TempDir()
	m := NewServicesModule()
	err := m.Init(Deps{
		Paths: config.Paths{
			BaseDir:     dir,
			ServicesDir: filepath.Join(dir, "services.d"),
			LogsDir:     filepath.Join(dir, "logs"),
			RuntimesDir: filepath.Join(dir, "runtimes"),
		},
		Config: func() config.Config { return config.Config{BindAddress: "127.0.0.1"} },
		ListPHPVersions: func() []phpmgr.PHPVersion {
			return []phpmgr.PHPVersion{{Version: "8.3.0", CGIExe: filepath.Join(dir, "php-cgi.exe"), Port: 9083}}
		},
		Log: func(string, string, string) {},
	})
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	if _, err := m.api.StartPHPPool("   "); err == nil {
		t.Fatal("expected error for blank PHP pool version")
	}
}

func TestLogsWatchLogFileRejectsDirectory(t *testing.T) {
	dir := t.TempDir()
	m := NewLogsModule(logs.NewRingBuffer(16))
	if err := m.Init(Deps{
		Paths:  config.Paths{LogsDir: dir},
		Config: func() config.Config { return config.Config{WWWRoots: []string{dir}} },
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	if err := m.api.WatchLogFile(dir, "plain"); err == nil {
		t.Fatal("expected WatchLogFile to reject a directory")
	}
}

func TestSitesListSitesPreservesRegisteredAliases(t *testing.T) {
	root := t.TempDir()
	siteDir := filepath.Join(root, "demo")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(t.TempDir(), "dev0.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	m := NewSitesModule()
	if err := m.Init(Deps{
		Paths:  config.Paths{CertsDir: filepath.Join(t.TempDir(), "certs")},
		DB:     db,
		Config: func() config.Config { return config.Config{TLD: "test", WWWRoots: []string{root}} },
		Log:    func(string, string, string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	rs, err := m.api.RegisterSite(store.RegisteredSite{
		Domain:  "demo.test",
		Path:    siteDir,
		Runtime: "php",
	})
	if err != nil {
		t.Fatalf("RegisterSite: %v", err)
	}
	if err := m.api.SetSiteAliases(rs.ID, []string{"api.demo.test"}); err != nil {
		t.Fatalf("SetSiteAliases: %v", err)
	}
	sites := m.api.ListSites()
	var found bool
	for _, s := range sites {
		if s.Domain == "demo.test" {
			found = true
			if s.ID != rs.ID {
				t.Fatalf("expected registered ID %q, got %q", rs.ID, s.ID)
			}
			if len(s.Aliases) != 1 || s.Aliases[0] != "api.demo.test" {
				t.Fatalf("expected alias preserved, got %+v", s.Aliases)
			}
		}
	}
	if !found {
		t.Fatalf("demo.test not found in ListSites: %+v", sites)
	}
}
