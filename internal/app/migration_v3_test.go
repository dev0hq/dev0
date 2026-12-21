package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestMigrationV2ToV3ConfigBackupAndDefaults(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	v2Raw := []byte(`{
  "schemaVersion": 2,
  "ui": {
    "theme": "dark",
    "density": "compact",
    "fontSize": 15,
    "translucentBackdrop": false
  },
  "network": {
    "wwwRoots": ["D:\\www"],
    "tld": "test",
    "bindAddress": "127.0.0.1",
    "webServer": "caddy",
    "dnsEnabled": false,
    "dnsPort": 5353
  },
  "runtimes": {
    "runtimeDir": ` + quoteJSON(t, paths.RuntimesDir) + `,
    "activePhp": "8.4"
  },
  "backupsAndLogs": {
    "backupDir": ` + quoteJSON(t, paths.BackupsDir) + `,
    "backupRetention": 12
  },
  "desktop": {
    "minimizeToTray": false,
    "notificationsEnabled": false
  },
  "safety": {
    "safeModeDefault": false
  },
  "mcp": {
    "enabled": true
  },
  "modules": {
    "enabledModules": ["services", "sites", "settings"],
    "disabledModules": ["redis"]
  },
  "overrides": {
    "keybindings": {"palette": "Ctrl+K"}
  }
}`)
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v2-seed-*.tmp", paths.ConfigFile, v2Raw, 0o600); err != nil {
		t.Fatalf("seed v2 config: %v", err)
	}

	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("config.Load v2->v3: %v", err)
	}
	if cfg.SchemaVersion != 3 {
		t.Fatalf("expected schemaVersion 3, got %d", cfg.SchemaVersion)
	}
	if cfg.Daemon.Enabled {
		t.Fatal("expected daemon.enabled to default to false after migration")
	}
	if cfg.Proxy.Engine != "caddy" {
		t.Fatalf("expected proxy.engine to inherit v2 webServer caddy, got %q", cfg.Proxy.Engine)
	}
	if cfg.SafeModeDefault || cfg.MinimizeToTray || cfg.NotificationsEnabled {
		t.Fatal("expected explicit false values preserved across v2->v3 migration")
	}
	if !cfg.MCPEnabled {
		t.Fatal("expected mcp.enabled=true preserved across v2->v3 migration")
	}

	backups, err := filepath.Glob(filepath.Join(paths.BaseDir, "config.v2.*.bak.json"))
	if err != nil {
		t.Fatalf("glob v2 backups: %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("expected 1 v2 backup, got %v", backups)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(backups[0])
		if err != nil {
			t.Fatalf("stat backup: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected backup mode 0600, got %o", perm)
		}
	}
	bakData, err := fsutil.ReadFileCapped(backups[0], 1<<20)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(bakData) != string(v2Raw) {
		t.Fatal("backup bytes do not match original v2 config")
	}
}

func TestMigrationV3RejectsFlatV1ConfigAndWorkspace(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	wantCfgErr := "config schemaVersion 1 is no longer supported in v3.0.0; upgrade through v2.5.x first"
	for _, raw := range []string{
		`{"theme":"dark"}`,
		`{"schemaVersion":1,"theme":"dark"}`,
	} {
		if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v1-*.tmp", paths.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(paths); err == nil || err.Error() != wantCfgErr {
			t.Fatalf("expected %q for %s, got %v", wantCfgErr, raw, err)
		}
	}

	wantWsErr := "workspace manifest v1 is no longer supported in v3.0.0; upgrade through v2.5.x first"
	wsDir := t.TempDir()
	wsPath := filepath.Join(wsDir, config.WorkspaceManifestFilename)
	for _, raw := range []string{
		`{"name":"old-app","phpVersion":"8.2"}`,
		`{"schemaVersion":1,"name":"old-app"}`,
	} {
		if err := fsutil.WriteAtomicTemp(wsDir, "ws-v1-*.tmp", wsPath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := config.LoadWorkspaceManifest(wsDir); err == nil || err.Error() != wantWsErr {
			t.Fatalf("expected %q for %s, got %v", wantWsErr, raw, err)
		}
	}
}

func TestMigrationV3NativeWebServerValidation(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	if cfg.WebServer != "nginx" || cfg.Proxy.Engine != "nginx" {
		t.Fatalf("expected default nginx, got webServer=%q proxy.engine=%q", cfg.WebServer, cfg.Proxy.Engine)
	}
	cfg.WebServer = "native"
	cfg.Proxy.Engine = "native"
	if err := config.Validate(cfg); err != nil {
		t.Fatalf("expected native webServer/proxy.engine valid, got %v", err)
	}
	norm := config.Normalize(cfg, paths)
	if norm.WebServer != "native" || norm.Proxy.Engine != "native" {
		t.Fatalf("expected native preserved by Normalize, got webServer=%q proxy.engine=%q", norm.WebServer, norm.Proxy.Engine)
	}
	cfg.WebServer = "invalid-engine"
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected invalid webServer to fail Validate")
	}
	cfg.WebServer = "native"
	cfg.Proxy.Engine = "invalid-engine"
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected invalid proxy.engine to fail Validate")
	}
}

func TestCLILegacyJSONRemovedV3(t *testing.T) {
	sub, subArgs, legacy := ParseCLIArgs([]string{"--legacy-json", "status"})
	if sub != "status" || len(subArgs) != 0 || !legacy {
		t.Fatalf("unexpected ParseCLIArgs result: sub=%q args=%v legacy=%v", sub, subArgs, legacy)
	}
	stdout, stderr, code := FormatCLIResponse(sub, map[string]any{"ok": true}, nil, legacy)
	wantErr := "--legacy-json was removed in v3.0.0; use the JSON envelope output"
	if code != 1 {
		t.Fatalf("expected exit code 1, got %d", code)
	}
	if !strings.Contains(stderr, wantErr) {
		t.Fatalf("expected stderr to contain %q, got %q", wantErr, stderr)
	}
	var env CLIEnvelope
	if err := json.Unmarshal(stdout, &env); err != nil {
		t.Fatalf("expected structured JSON error envelope on stdout, got %q (%v)", stdout, err)
	}
	if env.OK || env.Version != 3 || env.Command != "status" || env.Error != wantErr {
		t.Fatalf("unexpected error envelope: %+v", env)
	}
}
