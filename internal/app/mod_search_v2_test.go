package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

func TestGlobalSearchV2RankingCapAndRedaction(t *testing.T) {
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
		ID:     "db-secret",
		Label:  "Billing API token=supersecret12345",
		Engine: "postgres",
		Host:   "127.0.0.1",
		Port:   5432,
	})
	for i := 0; i < 80; i++ {
		_ = db.SaveSSHHost(store.SSHHost{
			ID:       fmt.Sprintf("ssh-%d", i),
			Label:    fmt.Sprintf("node-%d", i),
			Host:     "example.com",
			Port:     22,
			Username: "dev",
			AuthType: "key",
		})
	}

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	// Cap at 60.
	all := a.shellAPI.GlobalSearchV2("", 999)
	if len(all) != 60 {
		t.Fatalf("expected hard cap 60, got %d", len(all))
	}

	hits := a.shellAPI.GlobalSearchV2("billing", 20)
	if len(hits) == 0 {
		t.Fatal("expected billing hit")
	}
	if strings.Contains(hits[0].Title, "supersecret12345") || strings.Contains(hits[0].Subtitle, "supersecret12345") {
		t.Fatalf("expected secret redacted from search hit, got %+v", hits[0])
	}
}
