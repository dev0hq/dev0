package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestSchemaV6MigrationFromV3V4V5AndRejectsBelowV3(t *testing.T) {
	cases := []struct {
		name      string
		version   int
		payload   string
		wantProxy string
	}{
		{
			name:      "v4 preserves native and daemon config",
			version:   4,
			payload:   `{"schemaVersion":4,"ui":{"theme":"dark","density":"compact"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":8080,"httpsPort":8443},"daemon":{"enabled":false,"autoStart":false,"idleTimeoutSec":120}}`,
			wantProxy: "native",
		},
		{
			name:      "v5 preserves caddy windowSync and overlay",
			version:   5,
			payload:   `{"schemaVersion":5,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":80,"httpsPort":443},"windowSync":{"enabled":false,"syncActiveWorkspace":false},"activeOverlay":"staging"}`,
			wantProxy: "caddy",
		},
		{
			name:      "v6 preserves apache and defaults ownMCP/ownPTY false",
			version:   6,
			payload:   `{"schemaVersion":6,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"apache","httpPort":80,"httpsPort":443},"safety":{"safeModeDefault":false}}`,
			wantProxy: "apache",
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
			if cfg.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 7 {
				t.Fatalf("expected schemaVersion 7, got %d", cfg.SchemaVersion)
			}
			if cfg.Proxy.Engine != tc.wantProxy {
				t.Fatalf("expected proxy.engine %q, got %q", tc.wantProxy, cfg.Proxy.Engine)
			}
			if cfg.Daemon.OwnProxy || cfg.Daemon.OwnTunnels || cfg.Daemon.OwnScheduler || cfg.Daemon.OwnMCP || cfg.Daemon.OwnPTY {
				t.Fatalf("expected daemon ownership toggles default false, got %+v", cfg.Daemon)
			}
			if cfg.Worktrees.MaxActive != 10 || !cfg.Worktrees.AutoCleanup {
				t.Fatalf("unexpected v6 worktree defaults: %+v", cfg.Worktrees)
			}
			if !cfg.MCP.Policy.AllowNonProdSessionRules || cfg.MCP.Policy.MaxSessionRuleTTLMin != 60 || cfg.MCP.Policy.AuditExportMaxRows != 1000 {
				t.Fatalf("unexpected v6 mcp.policy defaults: %+v", cfg.MCP.Policy)
			}
			if tc.version == 6 && cfg.SafeModeDefault {
				t.Fatal("expected SafeModeDefault=false preserved from v6")
			}
			if tc.version == 4 && cfg.Daemon.Enabled {
				t.Fatal("expected Daemon.Enabled=false preserved from v4")
			}
			if tc.version == 5 && (cfg.ActiveOverlay != "staging" || cfg.WindowSync.Enabled) {
				t.Fatalf("expected v5 activeOverlay/windowSync preserved, got overlay=%q ws=%+v", cfg.ActiveOverlay, cfg.WindowSync)
			}
			pattern := filepath.Join(p.BaseDir, "config.v"+string(rune('0'+tc.version))+".*.bak.json")
			baks, err := filepath.Glob(pattern)
			if err != nil || len(baks) != 1 {
				t.Fatalf("expected 1 backup matching %s, got %v err=%v", pattern, baks, err)
			}
			if runtime.GOOS != "windows" {
				if info, sErr := os.Stat(baks[0]); sErr != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("expected 0600 backup perm, info=%v err=%v", info, sErr)
				}
			}
			rawBak, err := os.ReadFile(baks[0])
			if err != nil || string(rawBak) != tc.payload {
				t.Fatalf("backup mismatch: err=%v got=%q", err, string(rawBak))
			}
			rawDisk, err := os.ReadFile(p.ConfigFile)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if err := json.Unmarshal(rawDisk, &doc); err != nil {
				t.Fatal(err)
			}
			if doc["schemaVersion"] != float64(7) {
				t.Fatalf("expected on-disk schemaVersion 7, got %v", doc["schemaVersion"])
			}
		})
	}

	// Reject < v4 including v3 and v2 with clear upgrade-via-v7.x error.
	for _, legacy := range []string{
		`{"theme":"dark"}`,
		`{"schemaVersion":1,"theme":"dark"}`,
		`{"schemaVersion":2,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1","webServer":"caddy"}}`,
		`{"schemaVersion":3,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1","webServer":"apache"}}`,
	} {
		p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		if err := fsutil.WriteAtomicTemp(p.BaseDir, "legacy-*.tmp", p.ConfigFile, []byte(legacy), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "upgrade via v7.x") {
			t.Fatalf("expected upgrade via v7.x error for %s, got %v", legacy, err)
		}
		if rep, err := ValidateFile(p); err == nil || rep.Valid || !strings.Contains(rep.Error, "upgrade via v7.x") {
			t.Fatalf("expected ValidateFile upgrade via v7.x error for %s, got rep=%+v err=%v", legacy, rep, err)
		}
	}
}

func TestSchemaV6FieldsRoundTripAndValidation(t *testing.T) {
	p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(p)
	cfg.Daemon.OwnProxy = true
	cfg.Daemon.OwnTunnels = true
	cfg.Daemon.OwnScheduler = true
	cfg.Worktrees = WorktreesConfig{
		BaseDir:      filepath.Join(p.BaseDir, "wt"),
		DomainSuffix: "wt.test",
		AutoCloneDB:  true,
		AutoCleanup:  false,
		MaxActive:    25,
	}
	cfg.MCP.Policy = MCPPolicyConfig{
		AllowNonProdSessionRules: false,
		MaxSessionRuleTTLMin:     120,
		AuditExportMaxRows:       5000,
	}
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !got.Daemon.OwnProxy || !got.Daemon.OwnTunnels || !got.Daemon.OwnScheduler {
		t.Fatalf("daemon ownership flags lost: %+v", got.Daemon)
	}
	if got.Worktrees != cfg.Worktrees {
		t.Fatalf("worktrees round-trip mismatch: got=%+v want=%+v", got.Worktrees, cfg.Worktrees)
	}
	if got.MCP.Policy != cfg.MCP.Policy {
		t.Fatalf("mcp.policy round-trip mismatch: got=%+v want=%+v", got.MCP.Policy, cfg.MCP.Policy)
	}

	// Invalid values rejected.
	bad := cfg
	bad.Worktrees.MaxActive = 999
	if err := Validate(bad); err == nil {
		t.Fatal("expected invalid worktrees.maxActive rejected")
	}
	bad = cfg
	bad.Worktrees.BaseDir = `\\evil\share\wt`
	if err := Validate(bad); err == nil {
		t.Fatal("expected UNC worktrees.baseDir rejected")
	}
	bad = cfg
	bad.Worktrees.DomainSuffix = "../bad"
	if err := Validate(bad); err == nil {
		t.Fatal("expected traversal worktrees.domainSuffix rejected")
	}
	bad = cfg
	bad.MCP.Policy.MaxSessionRuleTTLMin = 9999
	if err := Validate(bad); err == nil {
		t.Fatal("expected invalid mcp.policy.maxSessionRuleTtlMin rejected")
	}
	bad = cfg
	bad.MCP.Policy.AuditExportMaxRows = 999999
	if err := Validate(bad); err == nil {
		t.Fatal("expected invalid mcp.policy.auditExportMaxRows rejected")
	}
}
