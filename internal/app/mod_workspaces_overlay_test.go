package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

func TestWorkspaceOverlaysAndBundleRoundTrip(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	p, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(p)
	cfg.SafeModeDefault = false
	db, err := store.Open(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_ = db.SaveDBConnection(store.DBConnection{
		ID:        "db-1",
		Label:     "App DB",
		Engine:    "mysql",
		Host:      "127.0.0.1",
		Port:      3306,
		Username:  "dev",
		SecretRef: "dev0/db/db-1",
		Env:       "local",
	})
	_ = db.SaveRedisConnection(store.RedisConnection{
		ID:        "red-1",
		Label:     "Cache",
		Host:      "127.0.0.1",
		Port:      6379,
		SecretRef: "dev0/redis/red-1",
		Env:       "local",
	})
	_ = db.SaveSSHHost(store.SSHHost{
		ID:       "ssh-1",
		Label:    "Staging",
		Host:     "staging.example.com",
		Port:     22,
		Username: "deploy",
		AuthType: "key",
	})

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	wsDir := t.TempDir()
	qDir := filepath.Join(wsDir, ".dev0", "queries")
	if err := os.MkdirAll(qDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(qDir, "orders.sql"), []byte("-- @dev0 name: Orders\nSELECT * FROM orders;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "schemaVersion": 6,
  "name": "shop",
  "domain": "shop.test",
  "queriesDir": ".dev0/queries",
  "overlays": {
    "staging": {"env": "staging", "dbConnId": "db-1", "httpEnv": "stg", "safeMode": false},
    "prod": {"env": "production", "dbConnId": "db-1", "safeMode": false}
  }
}`
	if err := os.WriteFile(filepath.Join(wsDir, config.WorkspaceManifestFilename), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	wmAny, _ := a.host.Get("workspaces")
	wm := wmAny.(*WorkspacesModule)

	overlays, err := wm.api.ListWorkspaceOverlays(wsDir)
	if err != nil || len(overlays) != 2 {
		t.Fatalf("ListWorkspaceOverlays got=%+v err=%v", overlays, err)
	}

	// Staging overlay works without confirmProd.
	res, err := wm.api.ApplyWorkspaceOverlay(wsDir, "staging", false)
	if err != nil || !res.Applied || res.Name != "staging" || res.IsProd {
		t.Fatalf("ApplyWorkspaceOverlay staging got=%+v err=%v", res, err)
	}

	// Prod overlay fails closed without confirmProd.
	if _, err := wm.api.ApplyWorkspaceOverlay(wsDir, "prod", false); err == nil {
		t.Fatal("expected prod overlay blocked without confirmProd")
	}
	// Prod overlay forces Safe Mode ON when confirmed.
	prodRes, err := wm.api.ApplyWorkspaceOverlay(wsDir, "prod", true)
	if err != nil || !prodRes.Applied || !prodRes.IsProd || !prodRes.SafeMode {
		t.Fatalf("ApplyWorkspaceOverlay prod got=%+v err=%v", prodRes, err)
	}
	if !a.getConfig().SafeModeDefault {
		t.Fatal("expected SafeModeDefault enabled after applying prod overlay")
	}

	// Export sanitized bundle & verify zero secrets + .dev0/queries/*.sql export.
	bundlePath := filepath.Join(t.TempDir(), "team.dev0.bundle")
	exp, err := wm.api.ExportDev0Bundle(wsDir, bundlePath)
	if err != nil || exp.DigestSHA256 == "" || exp.DBTemplates != 1 || exp.RedisTemplates != 1 || exp.SSHTemplates != 1 || exp.WorkspaceQueries != 1 {
		t.Fatalf("ExportDev0Bundle got=%+v err=%v", exp, err)
	}
	rawBundle, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawBundle), "secretRef") || strings.Contains(string(rawBundle), "dev0/db/db-1") {
		t.Fatalf("exported bundle leaked secretRef: %s", string(rawBundle))
	}

	// Fail-closed import with wrong/empty SHA-256.
	if _, err := wm.api.ImportDev0Bundle(bundlePath, ""); err == nil {
		t.Fatal("expected empty digest import rejected")
	}
	if _, err := wm.api.ImportDev0Bundle(bundlePath, strings.Repeat("f", 64)); err == nil {
		t.Fatal("expected bad digest import rejected")
	}

	// Dry-run preview shows creates before first import without mutating DB.
	prev1, err := wm.api.PreviewDev0Bundle(bundlePath, exp.DigestSHA256)
	if err != nil || prev1.Created != 3 || prev1.Updated != 0 || prev1.WorkspaceQueries != 1 {
		t.Fatalf("PreviewDev0Bundle before import got=%+v err=%v", prev1, err)
	}

	// Successful verified import.
	imp, err := wm.api.ImportDev0Bundle(bundlePath, exp.DigestSHA256)
	if err != nil || imp.ImportedDB != 1 || imp.ImportedRedis != 1 || imp.ImportedSSH != 1 || imp.Created != 3 {
		t.Fatalf("ImportDev0Bundle got=%+v err=%v", imp, err)
	}

	// Re-importing the exact same bundle is a deterministic upsert with 0 duplicates.
	prev2, err := wm.api.PreviewDev0Bundle(bundlePath, exp.DigestSHA256)
	if err != nil || prev2.Created != 0 || prev2.Unchanged != 3 {
		t.Fatalf("PreviewDev0Bundle after import expected unchanged=3, got=%+v err=%v", prev2, err)
	}
	imp2, err := wm.api.ImportDev0Bundle(bundlePath, exp.DigestSHA256)
	if err != nil || imp2.Created != 0 || imp2.Unchanged != 3 {
		t.Fatalf("ImportDev0Bundle second pass got=%+v err=%v", imp2, err)
	}
	if conns, cerr := db.ListDBConnections(); cerr != nil || len(conns) != 2 {
		t.Fatalf("expected 2 DB connections (original + 1 deterministic upsert), got %d err=%v", len(conns), cerr)
	}
}

func TestWorkspaceOverlaysAndBundleV7Manifest(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	p, err := config.ResolvePaths(baseDir)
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

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	wsDir := t.TempDir()
	manifestV7 := `{
  "schemaVersion": 7,
  "name": "v7-shop",
  "domain": "v7-shop.test",
  "worktree": {"redisPrefix": "wt:", "promptOnPrClose": true},
  "overlays": {
    "staging": {"env": "staging", "safeMode": true}
  }
}`
	if err := os.WriteFile(filepath.Join(wsDir, config.WorkspaceManifestFilename), []byte(manifestV7), 0o600); err != nil {
		t.Fatal(err)
	}

	wmAny, _ := a.host.Get("workspaces")
	wm := wmAny.(*WorkspacesModule)

	overlays, err := wm.api.ListWorkspaceOverlays(wsDir)
	if err != nil || len(overlays) != 1 || overlays[0].Name != "staging" {
		t.Fatalf("ListWorkspaceOverlays v7 got=%+v err=%v", overlays, err)
	}
	res, err := wm.api.ApplyWorkspaceOverlay(wsDir, "staging", false)
	if err != nil || !res.Applied || res.Name != "staging" {
		t.Fatalf("ApplyWorkspaceOverlay v7 got=%+v err=%v", res, err)
	}
	bundlePath := filepath.Join(t.TempDir(), "v7.dev0.bundle")
	exp, err := wm.api.ExportDev0Bundle(wsDir, bundlePath)
	if err != nil || exp.DigestSHA256 == "" {
		t.Fatalf("ExportDev0Bundle v7 got=%+v err=%v", exp, err)
	}
}
