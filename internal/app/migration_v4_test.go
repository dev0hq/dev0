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

// TestMigrationV4ToV7UpgradeAndRollbackDrill exercises a realistic v4 -> v7 upgrade
// preserving proxy engine choice (caddy), SQLite state, explicit false flags,
// timestamped 0600 backup, daemon.ownMCP/ownPTY safe opt-in defaults, and rollback drill.
func TestMigrationV4ToV7UpgradeAndRollbackDrill(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wwwDir := filepath.Join(baseDir, "projects")
	v4Raw := []byte(`{
  "schemaVersion": 4,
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
    "enabled": true,
    "mode": "read-only"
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
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v4-seed-*.tmp", paths.ConfigFile, v4Raw, 0o600); err != nil {
		t.Fatalf("seed v4 config.json: %v", err)
	}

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

	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load v4->v7: %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion || config.CurrentSchemaVersion != 7 {
		t.Fatalf("expected schemaVersion 7, got %d", cfg.SchemaVersion)
	}
	if cfg.Proxy.Engine != "caddy" || cfg.WebServer != "caddy" {
		t.Fatalf("expected caddy preserved, got proxy.engine=%q webServer=%q", cfg.Proxy.Engine, cfg.WebServer)
	}
	if cfg.Daemon.Enabled || cfg.Daemon.IdleTimeoutSec != 600 || cfg.Daemon.OwnMCP || cfg.Daemon.OwnPTY {
		t.Fatalf("unexpected migrated daemon config: %+v", cfg.Daemon)
	}
	if cfg.SafeModeDefault || cfg.MinimizeToTray || cfg.NotificationsEnabled {
		t.Fatal("expected explicit false booleans preserved across v4->v7")
	}

	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v4.*.bak.json"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 v4 backup file, got %v err=%v", backups, err)
	}
	if runtime.GOOS != "windows" {
		if info, sErr := os.Stat(backups[0]); sErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
		}
	}
	bakBytes, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil || string(bakBytes) != string(v4Raw) {
		t.Fatalf("backup mismatch: err=%v", err)
	}

	diskBytes, err := fsutil.ReadFileCapped(paths.ConfigFile, 1<<20)
	if err != nil {
		t.Fatalf("read migrated v7 config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(diskBytes, &doc); err != nil {
		t.Fatalf("unmarshal v7 config: %v", err)
	}
	if doc["schemaVersion"] != float64(7) {
		t.Fatalf("expected on-disk schemaVersion 7, got %v", doc["schemaVersion"])
	}

	reloaded, err := config.Load(paths)
	if err != nil || !reflect.DeepEqual(reloaded, cfg) {
		t.Fatalf("reload mismatch: err=%v got=%+v want=%+v", err, reloaded, cfg)
	}
	if after, _ := filepath.Glob(filepath.Join(paths.BaseDir, "config.v4.*.bak.json")); len(after) != 1 {
		t.Fatalf("expected still 1 backup after reload, got %v", after)
	}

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

	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "rollback-*.tmp", paths.ConfigFile, bakBytes, 0o600); err != nil {
		t.Fatalf("rollback write: %v", err)
	}
	rep, err := config.ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 4 {
		t.Fatalf("expected clean v4 validation after rollback, got rep=%+v err=%v", rep, err)
	}
}
