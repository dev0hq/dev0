package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/store"
)

// TestMigrationV8ToV9UpgradeAndRollbackDrill exercises a realistic v8 -> v9 upgrade
// preserving proxy engine choice (caddy), SQLite state, explicit false flags,
// timestamped 0600 backup, and rollback drill, while rejecting v5 and older configs.
func TestMigrationV8ToV9UpgradeAndRollbackDrill(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wwwDir := filepath.Join(baseDir, "projects")
	v8Raw := []byte(`{
  "schemaVersion": 8,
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
  "proxy": {"engine": "caddy", "httpPort": 8080, "httpsPort": 8443},
  "daemon": {"enabled": false, "autoStart": false, "idleTimeoutSec": 600, "ownDataPlane": false, "ownMCP": false},
  "safety": {"safeModeDefault": false},
  "desktop": {"minimizeToTray": false, "notificationsEnabled": false}
}`)
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v8-*.tmp", paths.ConfigFile, v8Raw, 0o600); err != nil {
		t.Fatalf("write v8 config: %v", err)
	}

	seedDB, err := store.Open(paths.Database)
	if err != nil {
		t.Fatalf("store.Open seed: %v", err)
	}
	if err := seedDB.SetKV("ui.lastView", "workspaces"); err != nil {
		t.Fatalf("SetKV: %v", err)
	}
	if err := seedDB.Close(); err != nil {
		t.Fatalf("seedDB.Close: %v", err)
	}

	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load v8->v9: %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion || config.CurrentSchemaVersion != 11 {
		t.Fatalf("expected schemaVersion 11, got %d", cfg.SchemaVersion)
	}
	if cfg.Proxy.Engine != "caddy" {
		t.Fatalf("expected caddy preserved, got proxy.engine=%q", cfg.Proxy.Engine)
	}
	if cfg.Daemon.Enabled || cfg.Daemon.IdleTimeoutSec != 600 || cfg.Daemon.OwnDataPlane || cfg.Daemon.OwnMCP {
		t.Fatalf("unexpected migrated daemon config: %+v", cfg.Daemon)
	}
	if cfg.SafeModeDefault || cfg.MinimizeToTray || cfg.NotificationsEnabled {
		t.Fatal("expected explicit false booleans preserved across v8->v9")
	}

	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v8.*.bak.json"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 v8 backup file, got %v err=%v", backups, err)
	}
	if runtime.GOOS != "windows" {
		if info, sErr := os.Stat(backups[0]); sErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
		}
	}
	bakBytes, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil || string(bakBytes) != string(v8Raw) {
		t.Fatalf("backup mismatch: err=%v", err)
	}

	diskBytes, err := fsutil.ReadFileCapped(paths.ConfigFile, 1<<20)
	if err != nil {
		t.Fatalf("read migrated v9 config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(diskBytes, &doc); err != nil {
		t.Fatalf("unmarshal v9 config: %v", err)
	}
	if doc["schemaVersion"] != float64(11) {
		t.Fatalf("expected on-disk schemaVersion 11, got %v", doc["schemaVersion"])
	}

	reloaded, err := config.Load(paths)
	if err != nil || !reflect.DeepEqual(reloaded, cfg) {
		t.Fatalf("reload mismatch: err=%v got=%+v want=%+v", err, reloaded, cfg)
	}

	// Rollback drill restores original v8 backup cleanly.
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "rollback-*.tmp", paths.ConfigFile, bakBytes, 0o600); err != nil {
		t.Fatalf("rollback write: %v", err)
	}
	rep, err := config.ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 8 {
		t.Fatalf("expected clean v8 validation after rollback, got rep=%+v err=%v", rep, err)
	}

	// Legacy v7, v6, v5 and v4 configs are explicitly rejected in v12.0.0.
	for _, old := range []string{`{"schemaVersion":7}`, `{"schemaVersion":6}`, `{"schemaVersion":5}`, `{"schemaVersion":4}`} {
		if err := fsutil.WriteAtomicTemp(paths.BaseDir, "old-*.tmp", paths.ConfigFile, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("expected %s rejected with upgrade-via-v11.x error, got %v", old, err)
		}
	}
}
