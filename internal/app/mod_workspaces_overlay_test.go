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
	manifest := `{
  "schemaVersion": 5,
  "name": "shop",
  "domain": "shop.test",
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

	// Export sanitized bundle & verify zero secrets.
	bundlePath := filepath.Join(t.TempDir(), "team.dev0.bundle")
	exp, err := wm.api.ExportDev0Bundle(wsDir, bundlePath)
	if err != nil || exp.DigestSHA256 == "" || exp.DBTemplates != 1 || exp.RedisTemplates != 1 || exp.SSHTemplates != 1 {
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

	// Successful verified import.
	imp, err := wm.api.ImportDev0Bundle(bundlePath, exp.DigestSHA256)
	if err != nil || imp.ImportedDB != 1 || imp.ImportedRedis != 1 || imp.ImportedSSH != 1 {
		t.Fatalf("ImportDev0Bundle got=%+v err=%v", imp, err)
	}
}
