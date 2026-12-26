package app

import (
	"fmt"
	"os"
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
	_ = db.SaveRedisConnection(store.RedisConnection{
		ID:    "red-standalone",
		Label: "SessionCacheRedis",
		Host:  "127.0.0.1",
		Port:  6379,
		Env:   "local",
	})
	_ = db.SaveWorktreeStack(store.WorktreeStack{
		ID:           "wt-search-1",
		SiteID:       "site-1",
		SiteDomain:   "shop.test",
		RepoPath:     t.TempDir(),
		Branch:       "feat/checkout-v2",
		Slug:         "feat-checkout-v2",
		WorktreePath: t.TempDir(),
		Domain:       "checkout-preview.shop.test",
		Status:       "active",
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

	wsDir := t.TempDir()
	qDir := filepath.Join(wsDir, ".dev0", "queries")
	if err := os.MkdirAll(qDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qDir, "active-users.sql"), []byte("-- @dev0 name: ActiveUsersReport\nSELECT 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })
	if wmAny, ok := a.host.Get("workspaces"); ok {
		wm := wmAny.(*WorkspacesModule)
		if deps, derr := wm.state(); derr == nil {
			_ = wm.setActiveWorkspace(deps, wsDir)
		}
	}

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

	// Standalone Redis connection indexed.
	redHits := a.shellAPI.GlobalSearchV2("SessionCacheRedis", 10)
	if len(redHits) == 0 || redHits[0].Kind != "redis_conn" {
		t.Fatalf("expected redis_conn hit, got %+v", redHits)
	}

	// Worktree stack indexed.
	wtHits := a.shellAPI.GlobalSearchV2("checkout-preview", 10)
	if len(wtHits) == 0 || wtHits[0].Kind != "worktree" {
		t.Fatalf("expected worktree hit, got %+v", wtHits)
	}

	// Repo .dev0/queries/*.sql indexed.
	sqlHits := a.shellAPI.GlobalSearchV2("ActiveUsersReport", 10)
	if len(sqlHits) == 0 || sqlHits[0].Kind != "workspace_query" {
		t.Fatalf("expected workspace_query hit, got %+v", sqlHits)
	}

	// Fuzzy subsequence match finds SessionCacheRedis via "scr".
	fzHits := a.shellAPI.GlobalSearchV2("scredis", 20)
	var sawFuzzyRedis bool
	for _, h := range fzHits {
		if h.Kind == "redis_conn" {
			sawFuzzyRedis = true
		}
	}
	if !sawFuzzyRedis {
		t.Fatalf("expected fuzzy match for redis_conn, got %+v", fzHits)
	}
}
