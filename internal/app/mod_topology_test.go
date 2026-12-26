package app

import (
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/phpmgr"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func TestGetStackTopology(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(p)
	db, err := store.Open(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_ = db.SaveDBConnection(store.DBConnection{
		ID:     "db-main",
		Label:  "Local MySQL",
		Engine: "mysql",
		Host:   "127.0.0.1",
		Port:   3306,
		Env:    "local",
	})

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	smAny, ok := a.host.Get("services")
	if !ok {
		t.Fatal("services module missing")
	}
	topo := smAny.(*ServicesModule).api.GetStackTopology()
	if topo.GeneratedAt == "" || len(topo.Nodes) == 0 {
		t.Fatalf("expected populated stack topology, got %+v", topo)
	}
	var sawProxy, sawDB bool
	for _, n := range topo.Nodes {
		if n.Kind == "proxy" {
			sawProxy = true
		}
		if n.Kind == "db" && n.ID == "db:db-main" {
			sawDB = true
		}
	}
	if !sawProxy || !sawDB {
		t.Fatalf("expected proxy and db nodes, sawProxy=%v sawDB=%v nodes=%+v", sawProxy, sawDB, topo.Nodes)
	}
}

func TestStackTopologySiteToPHPPoolEdgeReflectsPoolStatus(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(p)
	cfg.ActivePHP = "8.4"
	db, err := store.Open(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	smAny, ok := a.host.Get("services")
	if !ok {
		t.Fatal("services module missing")
	}
	sm := smAny.(*ServicesModule)
	sm.mu.Lock()
	sm.deps.ListSites = func() []vhosts.Site {
		return []vhosts.Site{{Domain: "blog.test", Runtime: "php", ProxyPort: 0}}
	}
	sm.deps.ListPHPVersions = func() []phpmgr.PHPVersion {
		return []phpmgr.PHPVersion{{Version: "8.4", Dir: t.TempDir(), Port: 9084}}
	}
	sm.mu.Unlock()

	topo := sm.api.GetStackTopology()
	poolStatus := ""
	for _, n := range topo.Nodes {
		if n.Kind == "php_pool" {
			poolStatus = n.Status
		}
	}
	if poolStatus == "" {
		t.Fatalf("expected php_pool node in topology, got %+v", topo.Nodes)
	}
	sawEdge := false
	for _, e := range topo.Edges {
		if e.From == "site:blog.test" && e.Kind == "fastcgi" {
			sawEdge = true
			wantActive := poolStatus == "running"
			if e.Active != wantActive {
				t.Fatalf("expected site->php_pool edge Active=%v for pool status %q, got %+v", wantActive, poolStatus, e)
			}
		}
	}
	if !sawEdge {
		t.Fatalf("expected site:blog.test -> php_pool edge, got %+v", topo.Edges)
	}
}
