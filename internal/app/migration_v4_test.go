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

// TestMigrationV5ToV8UpgradeAndRollbackDrill exercises a realistic v5 -> v8 upgrade
// preserving proxy engine choice (caddy), SQLite state, explicit false flags,
// timestamped 0600 backup, daemon.ownDataPlane safe opt-in default, and rollback drill.
func TestMigrationV5ToV8UpgradeAndRollbackDrill(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wwwDir := filepath.Join(baseDir, "projects")
	v5Raw := []byte(`{
  "schemaVersion": 5,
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
  "daemon": {"enabled": false, "autoStart": false, "idleTimeoutSec": 600},
  "safety": {"safeModeDefault": false},
  "desktop": {"minimizeToTray": false, "notificationsEnabled": false}
}`)
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v5-*.tmp", paths.ConfigFile, v5Raw, 0o600); err != nil {
		t.Fatalf("write v5 config: %v", err)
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
		t.Fatalf("config.Load v5->v8: %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion || config.CurrentSchemaVersion != 8 {
		t.Fatalf("expected schemaVersion 8, got %d", cfg.SchemaVersion)
	}
	if cfg.Proxy.Engine != "caddy" {
		t.Fatalf("expected caddy preserved, got proxy.engine=%q", cfg.Proxy.Engine)
	}
	if cfg.Daemon.Enabled || cfg.Daemon.IdleTimeoutSec != 600 || cfg.Daemon.OwnDataPlane {
		t.Fatalf("unexpected migrated daemon config: %+v", cfg.Daemon)
	}
	if cfg.SafeModeDefault || cfg.MinimizeToTray || cfg.NotificationsEnabled {
		t.Fatal("expected explicit false booleans preserved across v5->v8")
	}

	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v5.*.bak.json"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 v5 backup file, got %v err=%v", backups, err)
	}
	if runtime.GOOS != "windows" {
		if info, sErr := os.Stat(backups[0]); sErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
		}
	}
	bakBytes, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil || string(bakBytes) != string(v5Raw) {
		t.Fatalf("backup mismatch: err=%v", err)
	}

	diskBytes, err := fsutil.ReadFileCapped(paths.ConfigFile, 1<<20)
	if err != nil {
		t.Fatalf("read migrated v8 config: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(diskBytes, &doc); err != nil {
		t.Fatalf("unmarshal v8 config: %v", err)
	}
	if doc["schemaVersion"] != float64(8) {
		t.Fatalf("expected on-disk schemaVersion 8, got %v", doc["schemaVersion"])
	}

	reloaded, err := config.Load(paths)
	if err != nil || !reflect.DeepEqual(reloaded, cfg) {
		t.Fatalf("reload mismatch: err=%v got=%+v want=%+v", err, reloaded, cfg)
	}

	// Rollback drill restores original v5 backup cleanly.
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "rollback-*.tmp", paths.ConfigFile, bakBytes, 0o600); err != nil {
		t.Fatalf("rollback write: %v", err)
	}
	rep, err := config.ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 5 {
		t.Fatalf("expected clean v5 validation after rollback, got rep=%+v err=%v", rep, err)
	}

	// Legacy v4 config is explicitly rejected in v9.0.0.
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v4-*.tmp", paths.ConfigFile, []byte(`{"schemaVersion":4}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v8.x") {
		t.Fatalf("expected v4 rejected with upgrade-via-v8.x error, got %v", err)
	}
}
