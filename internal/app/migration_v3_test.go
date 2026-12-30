package app

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestMigrationV8RejectsLegacyBelowV5ConfigAndWorkspace(t *testing.T) {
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
		`{"schemaVersion":4,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":5,"ui":{"theme":"dark"}}`,
	} {
		if err := fsutil.WriteAtomicTemp(paths.BaseDir, "legacy-*.tmp", paths.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("expected upgrade via v11.x error for %s, got %v", raw, err)
		}
	}

	wsDir := t.TempDir()
	wsPath := filepath.Join(wsDir, config.WorkspaceManifestFilename)
	for _, raw := range []string{
		`{"name":"old-app","phpVersion":"8.2"}`,
		`{"schemaVersion":1,"name":"old-app"}`,
		`{"schemaVersion":2,"name":"old-app"}`,
		`{"schemaVersion":3,"name":"old-app"}`,
		`{"schemaVersion":4,"name":"old-app"}`,
		`{"schemaVersion":5,"name":"old-app"}`,
	} {
		if err := fsutil.WriteAtomicTemp(wsDir, "ws-legacy-*.tmp", wsPath, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := config.LoadWorkspaceManifest(wsDir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("expected upgrade via v11.x workspace error for %s, got %v", raw, err)
		}
	}
}

func TestMigrationV8NativeProxyDefaultAndValidation(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	if cfg.Proxy.Engine != "native" {
		t.Fatalf("expected fresh install default native, got proxy.engine=%q", cfg.Proxy.Engine)
	}
	if !cfg.Daemon.Enabled || !cfg.Daemon.AutoStart {
		t.Fatalf("expected fresh install default daemon enabled+autoStart, got %+v", cfg.Daemon)
	}
	if !cfg.Daemon.OwnDataPlane || !cfg.Daemon.OwnMCP {
		t.Fatalf("expected daemon.ownDataPlane and daemon.ownMCP to default true on fresh install, got %+v", cfg.Daemon)
	}
	cfg.Proxy.Engine = "caddy"
	if err := config.Validate(cfg); err != nil {
		t.Fatalf("expected caddy valid, got %v", err)
	}
	norm := config.Normalize(cfg, paths)
	if norm.Proxy.Engine != "caddy" {
		t.Fatalf("expected caddy preserved by Normalize, got proxy.engine=%q", norm.Proxy.Engine)
	}
	cfg.Proxy.Engine = "invalid-engine"
	if err := config.Validate(cfg); err == nil {
		t.Fatal("expected invalid proxy.engine to fail Validate")
	}
}
