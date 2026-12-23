package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestSchemaV5MigrationFromV2V3V4(t *testing.T) {
	cases := []struct {
		name      string
		version   int
		payload   string
		wantProxy string
	}{
		{
			name:      "v2 preserves caddy",
			version:   2,
			payload:   `{"schemaVersion":2,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1","webServer":"caddy"}}`,
			wantProxy: "caddy",
		},
		{
			name:      "v3 preserves apache and false flags",
			version:   3,
			payload:   `{"schemaVersion":3,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1","webServer":"apache"},"safety":{"safeModeDefault":false},"desktop":{"minimizeToTray":false}}`,
			wantProxy: "apache",
		},
		{
			name:      "v4 preserves native and daemon config",
			version:   4,
			payload:   `{"schemaVersion":4,"ui":{"theme":"dark","density":"compact"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":8080,"httpsPort":8443},"daemon":{"enabled":false,"autoStart":false,"idleTimeoutSec":120}}`,
			wantProxy: "native",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
			if err != nil {
				t.Fatal(err)
			}
			if err := p.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			if err := fsutil.WriteAtomicTemp(p.BaseDir, "seed-*.tmp", p.ConfigFile, []byte(tc.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			rep, err := ValidateFile(p)
			if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != tc.version {
				t.Fatalf("ValidateFile got rep=%+v err=%v", rep, err)
			}
			cfg, err := Load(p)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 5 {
				t.Fatalf("expected schemaVersion 5, got %d", cfg.SchemaVersion)
			}
			if cfg.Proxy.Engine != tc.wantProxy {
				t.Fatalf("expected proxy.engine %q, got %q", tc.wantProxy, cfg.Proxy.Engine)
			}
			if !cfg.WindowSync.Enabled || !cfg.WindowSync.SyncActiveWorkspace {
				t.Fatalf("expected v5 WindowSync defaults enabled, got %+v", cfg.WindowSync)
			}
			if tc.version == 3 && cfg.SafeModeDefault {
				t.Fatal("expected SafeModeDefault=false preserved from v3")
			}
			if tc.version == 4 && cfg.Daemon.Enabled {
				t.Fatal("expected Daemon.Enabled=false preserved from v4")
			}
			// Backup exists with exact original bytes.
			pattern := filepath.Join(p.BaseDir, "config.v"+string(rune('0'+tc.version))+".*.bak.json")
			baks, err := filepath.Glob(pattern)
			if err != nil || len(baks) != 1 {
				t.Fatalf("expected 1 backup matching %s, got %v err=%v", pattern, baks, err)
			}
			rawBak, err := os.ReadFile(baks[0])
			if err != nil || string(rawBak) != tc.payload {
				t.Fatalf("backup mismatch: err=%v got=%q", err, string(rawBak))
			}
			// Persisted file is schemaVersion 5.
			rawDisk, err := os.ReadFile(p.ConfigFile)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(rawDisk, &doc); err != nil {
				t.Fatal(err)
			}
			if doc["schemaVersion"] != float64(5) {
				t.Fatalf("expected on-disk schemaVersion 5, got %v", doc["schemaVersion"])
			}
		})
	}
}

func TestSchemaV5OverlayAndWindowSyncRoundTrip(t *testing.T) {
	p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(p)
	cfg.WindowSync = WindowSyncConfig{Enabled: false, SyncActiveWorkspace: false}
	cfg.ActiveOverlay = "staging"
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.ActiveOverlay != "staging" || reloaded.WindowSync.Enabled || reloaded.WindowSync.SyncActiveWorkspace {
		t.Fatalf("round-trip mismatch: overlay=%q windowSync=%+v", reloaded.ActiveOverlay, reloaded.WindowSync)
	}
	cfg.ActiveOverlay = "../evil"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid activeOverlay to fail Validate")
	}
	if _, err := json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
}
