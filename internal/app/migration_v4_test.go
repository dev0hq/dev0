package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

// TestMigrationV3ToV4UpgradeAndRollbackDrill exercises a realistic v3.4.x -> v4.0.0 upgrade
// preserving the user's non-native proxy choice (caddy), SQLite state, explicit false flags,
// timestamped 0600 backup, consolidated v4 JSON layout, and a clean rollback from the backup file.
func TestMigrationV3ToV4UpgradeAndRollbackDrill(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wwwDir := filepath.Join(baseDir, "projects")
	v3Raw := []byte(`{
  "schemaVersion": 3,
  "ui": {
    "theme": "dark",
    "accentOverride": "#38bdf8",
    "density": "compact",
    "fontSize": 15,
    "translucentBackdrop": true
  },
  "network": {
    "wwwRoots": [` + quoteJSON(t, wwwDir) + `],
    "tld": "local",
    "bindAddress": "127.0.0.1",
    "webServer": "caddy",
    "dnsEnabled": true,
    "dnsPort": 5353
  },
  "runtimes": {
    "runtimeDir": ` + quoteJSON(t, paths.RuntimesDir) + `,
    "activePhp": "8.4",
    "defaultEditor": "zed"
  },
  "backupsAndLogs": {
    "backupDir": ` + quoteJSON(t, paths.BackupsDir) + `,
    "backupRetention": 14,
    "backupSchedule": "daily",
    "logRotateMaxMb": 25,
    "logRotateKeep": 5
  },
  "desktop": {
    "minimizeToTray": false,
    "notificationsEnabled": false,
    "globalHotkey": "Ctrl+Shift+D"
  },
  "safety": {
    "safeModeDefault": false
  },
  "mcp": {
    "enabled": true
  },
  "modules": {
    "enabledModules": ["services", "sites", "logs", "database", "settings"],
    "disabledModules": ["redis", "http"]
  },
  "overrides": {
    "keybindings": {"palette": "Ctrl+Space"},
    "servicePorts": {"mysql": 3307}
  },
  "daemon": {
    "enabled": false,
    "autoStart": false,
    "idleTimeoutSec": 600
  },
  "remotes": {
    "defaultTimeoutSec": 45,
    "allowAutoTunnel": true
  },
  "proxy": {
    "engine": "caddy",
    "httpPort": 8080,
    "httpsPort": 8443,
    "trafficCapture": true
  }
}`)
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v3-seed-*.tmp", paths.ConfigFile, v3Raw, 0o600); err != nil {
		t.Fatalf("seed v3 config.json: %v", err)
	}

	// Seed v3 SQLite records.
	seedDB, err := store.Open(paths.Database)
	if err != nil {
		t.Fatalf("store.Open seed: %v", err)
	}
	if err := seedDB.SetKV("ui.lastView", "workspaces"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	if err := seedDB.SaveRegisteredSite(store.RegisteredSite{
		ID:         "site-api",
		Domain:     "api.local",
		Path:       filepath.Join(wwwDir, "api"),
		Runtime:    "php",
		ProxyPort:  8080,
		TLSEnabled: true,
	}); err != nil {
		t.Fatalf("SaveRegisteredSite: %v", err)
	}
	if err := seedDB.Close(); err != nil {
		t.Fatalf("seedDB.Close: %v", err)
	}

	// 1. Upgrade boot: config.Load auto-migrates v3 -> v4.
	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load v3->v4: %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion {
		t.Fatalf("expected schemaVersion %d, got %d", config.CurrentSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.Proxy.Engine != "caddy" || cfg.WebServer != "caddy" {
		t.Fatalf("expected existing user's caddy choice preserved, got proxy.engine=%q webServer=%q", cfg.Proxy.Engine, cfg.WebServer)
	}
	if cfg.Daemon.Enabled || cfg.Daemon.IdleTimeoutSec != 600 {
		t.Fatalf("expected existing daemon config preserved, got %+v", cfg.Daemon)
	}
	if cfg.SafeModeDefault || cfg.MinimizeToTray || cfg.NotificationsEnabled {
		t.Fatal("expected explicit false booleans preserved across v3->v4")
	}
	if !cfg.MCP.Enabled || cfg.MCP.Mode != "read-only" || cfg.MCP.Port != 0 {
		t.Fatalf("expected structured mcp section populated, got %+v", cfg.MCP)
	}

	// 2. Verify backup file config.v3.*.bak.json (0600, exact bytes).
	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v3.*.bak.json"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 v3 backup file, got %v err=%v", backups, err)
	}
	if runtime.GOOS != "windows" {
		if info, sErr := os.Stat(backups[0]); sErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
		}
	}
	bakBytes, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil || string(bakBytes) != string(v3Raw) {
		t.Fatalf("backup mismatch: err=%v", err)
	}

	// 3. Verify on-disk v4 JSON drops network.webServer and includes structured mcp.
	diskBytes, err := fsutil.ReadFileCapped(paths.ConfigFile, 1<<20)
	if err != nil {
		t.Fatalf("read migrated v4 config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(diskBytes, &doc); err != nil {
		t.Fatalf("unmarshal v4 config: %v", err)
	}
	if doc["schemaVersion"] != float64(config.CurrentSchemaVersion) {
		t.Fatalf("expected on-disk schemaVersion %d, got %v", config.CurrentSchemaVersion, doc["schemaVersion"])
	}
	netSec, _ := doc["network"].(map[string]any)
	if _, hasLegacy := netSec["webServer"]; hasLegacy {
		t.Fatal("v4 config.json network section must not retain legacy webServer field")
	}
	mcpSec, _ := doc["mcp"].(map[string]any)
	if mcpSec["enabled"] != true || mcpSec["mode"] != "read-only" {
		t.Fatalf("unexpected v4 mcp section on disk: %+v", mcpSec)
	}

	// 4. Reload is lossless and creates no second backup.
	reloaded, err := config.Load(paths)
	if err != nil || !reflect.DeepEqual(reloaded, cfg) {
		t.Fatalf("reload mismatch: err=%v got=%+v want=%+v", err, reloaded, cfg)
	}
	if after, _ := filepath.Glob(filepath.Join(paths.BaseDir, "config.v3.*.bak.json")); len(after) != 1 {
		t.Fatalf("expected still 1 backup after reload, got %v", after)
	}

	// 5. Boot App facade with migrated v4 config & existing SQLite DB.
	db, err := store.Open(paths.Database)
	if err != nil {
		t.Fatalf("store.Open reopen: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	appInst, err := newAppWithDeps(paths, reloaded, db, newMemSecrets(), nil)
	if err != nil {
		t.Fatalf("newAppWithDeps: %v", err)
	}
	t.Cleanup(func() { appInst.host.CloseAll() })
	if v, ok, err := db.GetKV("ui.lastView"); err != nil || !ok || v != "workspaces" {
		t.Fatalf("expected preserved KV ui.lastView=workspaces, got %q ok=%v err=%v", v, ok, err)
	}
	if sites, err := db.ListRegisteredSites(); err != nil || len(sites) != 1 || sites[0].Domain != "api.local" {
		t.Fatalf("expected preserved site api.local, got %+v err=%v", sites, err)
	}

	// 6. Rollback drill: restore config.v3.*.bak.json back over config.json and verify ValidateFile
	// recognizes valid schemaVersion 3 needing migration cleanly without corruption.
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "rollback-*.tmp", paths.ConfigFile, bakBytes, 0o600); err != nil {
		t.Fatalf("rollback write: %v", err)
	}
	rep, err := config.ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 3 {
		t.Fatalf("expected clean v3 validation after rollback, got rep=%+v err=%v", rep, err)
	}
}
