package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSchemaV10DefaultsMigrationAndRollbackDrill(t *testing.T) {
	p, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(p)
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 11 {
		t.Fatalf("expected CurrentSchemaVersion=11, got %d (const=%d)", def.SchemaVersion, CurrentSchemaVersion)
	}

	// Reject schemaVersion 7 and lower explicitly.
	for _, oldVer := range []int{7, 6, 5, 4, 3, 2, 1} {
		raw := []byte(`{"schemaVersion":` + string(rune('0'+oldVer)) + `,"proxy":{"engine":"nginx"}}`)
		if err := os.MkdirAll(p.BaseDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.ConfigFile, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via v11.x") {
			t.Fatalf("expected upgrade-via-v11.x error for config v%d, got %v", oldVer, err)
		}
		rep, err := ValidateFile(p)
		if err == nil || rep.Valid {
			t.Fatalf("expected ValidateFile to reject config v%d, got rep=%+v err=%v", oldVer, rep, err)
		}
	}

	// Lossless v9 -> v11 migration preserving explicit false flags, activeOverlay, and creating backup.
	origV9 := []byte(`{
  "schemaVersion": 9,
  "ui": {"theme": "dark", "density": "compact", "fontSize": 13},
  "network": {"tld": "local", "bindAddress": "127.0.0.1"},
  "proxy": {"engine": "caddy", "httpPort": 8080, "httpsPort": 8443},
  "daemon": {"enabled": true, "autoStart": true, "idleTimeoutSec": 120, "ownMCP": false, "ownDataPlane": false},
  "activeOverlay": "staging"
}
`)
	if err := os.WriteFile(p.ConfigFile, origV9, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load v9->v11 migration: %v", err)
	}
	if cfg.SchemaVersion != 11 || cfg.Proxy.Engine != "caddy" || cfg.ActiveOverlay != "staging" {
		t.Fatalf("unexpected migrated config: %+v", cfg)
	}
	if cfg.Daemon.OwnMCP || cfg.Daemon.OwnDataPlane {
		t.Fatalf("expected explicit false daemon flags preserved during v9->v11 migration: %+v", cfg.Daemon)
	}
	matches, err := filepath.Glob(filepath.Join(p.BaseDir, "config.v9.*.bak.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 config.v9.*.bak.json backup, got %v (err=%v)", matches, err)
	}

	// Automated rollback drill: restore backup bytes and verify exact v9 restoration.
	bakBytes, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bakBytes, origV9) {
		t.Fatal("backup file contents do not match original v9 config")
	}
	if err := os.WriteFile(p.ConfigFile, bakBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(p)
	if err != nil || !rep.Valid || rep.SchemaVersion != 9 || !rep.NeedsMigrate {
		t.Fatalf("expected restored v9 config valid and needing migration, got rep=%+v err=%v", rep, err)
	}

	// Lossless v8 and v10 -> v11 migration.
	for _, tc := range []struct {
		ver int
		raw string
	}{
		{8, `{"schemaVersion":8,"proxy":{"engine":"apache"},"daemon":{"enabled":true,"ownMCP":true,"ownDataPlane":false}}`},
		{10, `{"schemaVersion":10,"proxy":{"engine":"nginx"},"daemon":{"enabled":true,"ownMCP":false,"ownDataPlane":true}}`},
	} {
		dir := t.TempDir()
		tp, _ := ResolvePaths(dir)
		if err := os.WriteFile(tp.ConfigFile, []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Load(tp)
		if err != nil {
			t.Fatalf("Load v%d->v11: %v", tc.ver, err)
		}
		if got.SchemaVersion != 11 {
			t.Fatalf("v%d migrated schemaVersion = %d, want 11", tc.ver, got.SchemaVersion)
		}
		if tc.ver == 8 && (!got.Daemon.OwnMCP || got.Daemon.OwnDataPlane) {
			t.Fatalf("v8->v11 daemon flags mismatch: %+v", got.Daemon)
		}
		if tc.ver == 10 && (got.Daemon.OwnMCP || !got.Daemon.OwnDataPlane) {
			t.Fatalf("v10->v11 daemon flags mismatch: %+v", got.Daemon)
		}
		pattern := filepath.Join(tp.BaseDir, "config.v"+strings.TrimSpace(map[int]string{8: "8", 10: "10"}[tc.ver])+".*.bak.json")
		baks, _ := filepath.Glob(pattern)
		if len(baks) != 1 {
			t.Fatalf("expected backup matching %s, got %v", pattern, baks)
		}
	}
}

func TestWorkspaceManifestV10MigrationAndRollback(t *testing.T) {
	if WorkspaceSchemaVersionV10 != 10 || WorkspaceSchemaVersionMin != 8 {
		t.Fatalf("unexpected workspace constants: cur=%d min=%d", WorkspaceSchemaVersionV10, WorkspaceSchemaVersionMin)
	}
	dir := t.TempDir()
	wsPath := filepath.Join(dir, WorkspaceManifestFilename)

	// Reject v7.
	if _, _, err := ParseWorkspaceManifestV10([]byte(`{"schemaVersion":7,"name":"old"}`)); err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via v11.x") {
		t.Fatalf("expected v7 workspace rejected with upgrade-via-v11.x hint, got %v", err)
	}

	// Migrate v9 -> v10 with backup and verify rollback.
	origV9 := []byte(`{"schemaVersion":9,"name":"demo","domain":"demo.test","activeOverlay":"staging"}`)
	if err := os.WriteFile(wsPath, origV9, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigrateWorkspaceFileV10(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFileV10: %v", err)
	}
	m, needsMig, err := LoadWorkspaceManifestV10(dir)
	if err != nil || needsMig || m == nil || m.SchemaVersion != 10 || m.ActiveOverlay != "staging" {
		t.Fatalf("unexpected migrated workspace manifest: m=%+v needsMig=%v err=%v", m, needsMig, err)
	}
	baks, _ := filepath.Glob(filepath.Join(dir, ".dev0.v9.*.bak.json"))
	if len(baks) != 1 {
		t.Fatalf("expected 1 .dev0.v9.*.bak.json backup, got %v", baks)
	}
	bakData, _ := os.ReadFile(baks[0])
	if !bytes.Equal(bakData, origV9) {
		t.Fatal("workspace backup does not match original v9 manifest")
	}
	// Parse restored backup as valid v9 that needs migration to v10.
	var rawMap map[string]any
	if err := json.Unmarshal(bakData, &rawMap); err != nil || rawMap["schemaVersion"] != float64(9) {
		t.Fatalf("restored workspace backup invalid: %v", err)
	}
}
