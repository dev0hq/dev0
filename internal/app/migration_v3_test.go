package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestMigrationV4RejectsLegacyBelowV2ConfigAndWorkspace(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	for _, raw := range []string{
		`{"theme":"dark"}`,
		`{"schemaVersion":1,"theme":"dark"}`,
		`{"schemaVersion":2,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":3,"ui":{"theme":"dark"}}`,
	} {
		if err := fsutil.WriteAtomicTemp(paths.BaseDir, "legacy-*.tmp", paths.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected upgrade via v7.x error for %s, got %v", raw, err)
		}
	}

	wsDir := t.TempDir()
	wsPath := filepath.Join(wsDir, config.WorkspaceManifestFilename)
	for _, raw := range []string{
		`{"name":"old-app","phpVersion":"8.2"}`,
		`{"schemaVersion":1,"name":"old-app"}`,
		`{"schemaVersion":2,"name":"old-app"}`,
		`{"schemaVersion":3,"name":"old-app"}`,
	} {
		if err := fsutil.WriteAtomicTemp(wsDir, "ws-legacy-*.tmp", wsPath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := config.LoadWorkspaceManifest(wsDir); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected upgrade via v7.x workspace error for %s, got %v", raw, err)
		}
	}
}

func TestMigrationV4NativeProxyDefaultAndValidation(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	if cfg.Proxy.Engine != "native" || cfg.WebServer != "native" {
		t.Fatalf("expected fresh install default native, got proxy.engine=%q webServer=%q", cfg.Proxy.Engine, cfg.WebServer)
	}
	if !cfg.Daemon.Enabled || !cfg.Daemon.AutoStart {
		t.Fatalf("expected fresh install default daemon enabled+autoStart, got %+v", cfg.Daemon)
	}
	cfg.Proxy.Engine = "caddy"
	if err := config.Validate(cfg); err != nil {
		t.Fatalf("expected caddy valid, got %v", err)
	}
	norm := config.Normalize(cfg, paths)
	if norm.Proxy.Engine != "caddy" || norm.WebServer != "caddy" {
		t.Fatalf("expected caddy preserved by Normalize, got proxy.engine=%q webServer=%q", norm.Proxy.Engine, norm.WebServer)
	}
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
