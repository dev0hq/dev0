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

func TestMigrationV9FromV6V7V8AndRejectsBelowV6(t *testing.T) {
	cases := []struct {
		name      string
		version   int
		raw       string
		wantProxy string
	}{
		{
			name:      "v8 to v11",
			version:   8,
			raw:       `{"schemaVersion":8,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"nginx","httpPort":80,"httpsPort":443},"windowSync":{"enabled":false,"syncActiveWorkspace":true},"activeOverlay":"staging","daemon":{"enabled":true,"ownDataPlane":false,"ownMCP":false}}`,
			wantProxy: "nginx",
		},
		{
			name:      "v9 to v11",
			version:   9,
			raw:       `{"schemaVersion":9,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":80,"httpsPort":443},"daemon":{"enabled":true,"autoStart":true,"ownProxy":true,"ownTunnels":false,"ownScheduler":true,"ownDataPlane":false,"ownMCP":false},"worktrees":{"maxActive":15,"autoCleanup":false},"mcp":{"policy":{"allowNonProdSessionRules":false,"maxSessionRuleTtlMin":30,"auditExportMaxRows":500}}}`,
			wantProxy: "native",
		},
		{
			name:      "v10 to v11",
			version:   10,
			raw:       `{"schemaVersion":10,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":8080,"httpsPort":8443},"safety":{"safeModeDefault":false},"daemon":{"enabled":true,"ownDataPlane":false,"ownMCP":false}}`,
			wantProxy: "caddy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
			if err != nil {
				t.Fatal(err)
			}
			if err := paths.EnsureDirs(); err != nil {
				t.Fatal(err)
			}
			if err := fsutil.WriteAtomicTemp(paths.BaseDir, "seed-*.tmp", paths.ConfigFile, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			rep, err := config.ValidateFile(paths)
			if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != tc.version {
				t.Fatalf("ValidateFile: rep=%+v err=%v", rep, err)
			}
			cfg, err := config.Load(paths)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.SchemaVersion != 11 {
				t.Fatalf("expected schemaVersion 11, got %d", cfg.SchemaVersion)
			}
			if cfg.Proxy.Engine != tc.wantProxy {
				t.Fatalf("expected proxy.engine %q, got %q", tc.wantProxy, cfg.Proxy.Engine)
			}
			if cfg.Daemon.OwnDataPlane {
				t.Fatalf("expected ownDataPlane preserved/default false after migration, got %+v", cfg.Daemon)
			}
			if tc.version == 10 && cfg.SafeModeDefault {
				t.Fatal("expected safeModeDefault=false preserved from v10")
			}
			if tc.version == 8 && (cfg.ActiveOverlay != "staging" || cfg.WindowSync.Enabled) {
				t.Fatalf("expected v8 overlay/windowSync preserved: overlay=%q ws=%+v", cfg.ActiveOverlay, cfg.WindowSync)
			}
			if tc.version == 9 && (!cfg.Daemon.OwnProxy || !cfg.Daemon.OwnScheduler || cfg.Worktrees.MaxActive != 15 || cfg.MCP.Policy.AuditExportMaxRows != 500) {
				t.Fatalf("expected v9 fields preserved: daemon=%+v wt=%+v policy=%+v", cfg.Daemon, cfg.Worktrees, cfg.MCP.Policy)
			}

			pattern := filepath.Join(paths.BaseDir, "config.v"+map[int]string{8: "8", 9: "9", 10: "10"}[tc.version]+".*.bak.json")
			baks, err := filepath.Glob(pattern)
			if err != nil || len(baks) != 1 {
				t.Fatalf("expected 1 backup matching %s, got %v err=%v", pattern, baks, err)
			}
			if runtime.GOOS != "windows" {
				if info, sErr := os.Stat(baks[0]); sErr != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
				}
			}
			bakData, err := os.ReadFile(baks[0])
			if err != nil || string(bakData) != tc.raw {
				t.Fatalf("backup content mismatch: err=%v", err)
			}

			// Verify persisted JSON has schemaVersion: 11 and explicit ownDataPlane false.
			disk, err := os.ReadFile(paths.ConfigFile)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(disk, &doc); err != nil {
				t.Fatal(err)
			}
			if doc["schemaVersion"] != float64(11) {
				t.Fatalf("expected on-disk schemaVersion 11, got %v", doc["schemaVersion"])
			}
			dm, _ := doc["daemon"].(map[string]any)
			if dm["ownDataPlane"] != false {
				t.Fatalf("expected ownDataPlane false on disk, got %+v", dm)
			}
		})
	}

	// Reject < v8 configs explicitly pointing users to v11.x.
	for _, raw := range []string{
		`{"theme":"dark"}`,
		`{"schemaVersion":1,"theme":"dark"}`,
		`{"schemaVersion":2,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":3,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":4,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":5,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":6,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":7,"ui":{"theme":"dark"}}`,
	} {
		paths, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
		if err != nil {
			t.Fatal(err)
		}
		if err := paths.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		if err := fsutil.WriteAtomicTemp(paths.BaseDir, "legacy-*.tmp", paths.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("expected upgrade via v11.x error for %s, got %v", raw, err)
		}
	}
}

func TestWorkspaceManifestV7MigrationAndTemplateValidation(t *testing.T) {
	dir := t.TempDir()
	wsPath := filepath.Join(dir, config.WorkspaceManifestFilename)
	v7Raw := `{"schemaVersion":7,"name":"wt-app","queriesDir":".dev0/queries","worktree":{"baseDir":".wt","domainSuffix":"wt.test","cloneDb":true,"postCreate":["echo ready"]}}`
	if err := fsutil.WriteAtomicTemp(dir, "ws-*.tmp", wsPath, []byte(v7Raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.MigrateWorkspaceFileV7(dir); err == nil || !strings.Contains(err.Error(), "v11.x") {
		t.Fatalf("expected v7 workspace rejection directing upgrade via v11.x, got %v", err)
	}
	v8Raw := `{"schemaVersion":8,"name":"wt-app","queriesDir":".dev0/queries","worktree":{"baseDir":".wt","domainSuffix":"wt.test","cloneDb":true,"postCreate":["echo ready"]}}`
	if err := fsutil.WriteAtomicTemp(dir, "ws-*.tmp", wsPath, []byte(v8Raw), 0o644); err != nil {
		t.Fatal(err)
	}
	mf, needMig, err := config.LoadWorkspaceManifestV8(dir)
	if err != nil || needMig || mf == nil || mf.SchemaVersion != 8 || mf.Worktree == nil || !mf.Worktree.CloneDB {
		t.Fatalf("unexpected v8 workspace: mf=%+v needMig=%v err=%v", mf, needMig, err)
	}

	// Reject glob characters in redisPrefix.
	bad := `{"schemaVersion":8,"name":"bad","worktree":{"redisPrefix":"app_*_"}}`
	if _, _, err := config.ParseWorkspaceManifestV8([]byte(bad)); err == nil || !strings.Contains(err.Error(), "redisPrefix") {
		t.Fatalf("expected redisPrefix rejection for glob, got %v", err)
	}
}
