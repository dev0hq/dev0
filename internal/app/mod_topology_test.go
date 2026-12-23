package app

import (
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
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
