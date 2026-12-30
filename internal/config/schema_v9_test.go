package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSchemaV9DefaultsAndRoundTrip(t *testing.T) {
	p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(p)
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 11 {
		t.Fatalf("expected CurrentSchemaVersion=11, got %d (const=%d)", def.SchemaVersion, CurrentSchemaVersion)
	}
	if !def.Daemon.OwnDataPlane || !def.Daemon.OwnMCP {
		t.Fatalf("expected fresh installs to default daemon.ownDataPlane=true and daemon.ownMCP=true, got %+v", def.Daemon)
	}
	if def.Proxy.Engine != "native" {
		t.Fatalf("expected proxy.engine=native, got %q", def.Proxy.Engine)
	}

	// Explicit false must round-trip cleanly without flipping back to true.
	def.Daemon.OwnDataPlane = false
	def.Daemon.OwnMCP = false
	def.ActiveOverlay = "staging"
	if err := Save(p, def); err != nil {
		t.Fatalf("Save v11: %v", err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatalf("Load v11: %v", err)
	}
	if got.SchemaVersion != 11 || got.Daemon.OwnDataPlane || got.Daemon.OwnMCP || got.ActiveOverlay != "staging" {
		t.Fatalf("unexpected v11 round-trip: %+v", got)
	}
	rep, err := ValidateFile(p)
	if err != nil || !rep.Valid || rep.NeedsMigrate || rep.SchemaVersion != 11 {
		t.Fatalf("ValidateFile v11: rep=%+v err=%v", rep, err)
	}
}

func TestSchemaV9RejectsBelowV6AndMigratesV6V7V8(t *testing.T) {
	for _, oldVer := range []int{0, 1, 2, 3, 4, 5, 6, 7} {
		p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.ConfigFile, []byte(`{"schemaVersion":`+string(rune('0'+oldVer))+`}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%d Load expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
		if rep, err := ValidateFile(p); err == nil || rep.Valid || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%d ValidateFile expected upgrade-via-v11.x error, got rep=%+v err=%v", oldVer, rep, err)
		}
	}

	for _, tc := range []struct {
		srcVer           int
		inOwnMCP         bool
		inOwnDataPlane   bool
		wantOwnMCP       bool
		wantOwnDataPlane bool
	}{
		{8, false, false, false, false},
		{8, true, true, true, true},
		{9, false, false, false, false},
		{9, true, true, true, true},
		{10, false, true, false, true},
	} {
		p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		raw := map[string]any{
			"schemaVersion": tc.srcVer,
			"ui":            map[string]any{"theme": "dark", "density": "compact", "fontSize": 13},
			"network":       map[string]any{"tld": "test", "bindAddress": "127.0.0.1", "wwwRoots": []string{p.BaseDir}},
			"proxy":         map[string]any{"engine": "caddy", "httpPort": 8080, "httpsPort": 8443},
			"mcp":           map[string]any{"enabled": true, "mode": "read-only"},
			"daemon": map[string]any{
				"enabled":        true,
				"autoStart":      false,
				"idleTimeoutSec": 120,
				"ownMCP":         tc.inOwnMCP,
				"ownDataPlane":   tc.inOwnDataPlane,
			},
		}
		b, _ := json.MarshalIndent(raw, "", "  ")
		if err := os.WriteFile(p.ConfigFile, b, 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := ValidateFile(p)
		if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != tc.srcVer {
			t.Fatalf("v%d ValidateFile: rep=%+v err=%v", tc.srcVer, rep, err)
		}
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("v%d Load migrate: %v", tc.srcVer, err)
		}
		if cfg.SchemaVersion != 11 || cfg.Proxy.Engine != "caddy" || !cfg.MCP.Enabled || cfg.Daemon.AutoStart {
			t.Fatalf("v%d migration mismatch: %+v", tc.srcVer, cfg)
		}
		if cfg.Daemon.OwnMCP != tc.wantOwnMCP || cfg.Daemon.OwnDataPlane != tc.wantOwnDataPlane {
			t.Fatalf("v%d daemon ownership mismatch: got=%+v want=(ownMCP=%v,ownDataPlane=%v)", tc.srcVer, cfg.Daemon, tc.wantOwnMCP, tc.wantOwnDataPlane)
		}

		entries, _ := os.ReadDir(p.BaseDir)
		foundBak := false
		wantPrefix := "config.v" + map[int]string{8: "8", 9: "9", 10: "10"}[tc.srcVer] + "."
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), wantPrefix) && strings.HasSuffix(e.Name(), ".bak.json") {
				foundBak = true
				if runtime.GOOS != "windows" {
					info, _ := e.Info()
					if info.Mode().Perm() != 0o600 {
						t.Fatalf("backup %s mode = %o, want 0600", e.Name(), info.Mode().Perm())
					}
				}
			}
		}
		if !foundBak {
			t.Fatalf("expected backup matching %s*.bak.json for v%d migration", wantPrefix, tc.srcVer)
		}
	}

	// Omitted daemon.ownMCP / daemon.ownDataPlane in v8/v9 MUST stay false during v11 migration.
	for _, srcVer := range []int{8, 9} {
		p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.EnsureDirs(); err != nil {
			t.Fatal(err)
		}
		raw := map[string]any{
			"schemaVersion": srcVer,
			"ui":            map[string]any{"theme": "dark", "density": "compact", "fontSize": 13},
			"network":       map[string]any{"tld": "test", "bindAddress": "127.0.0.1", "wwwRoots": []string{p.BaseDir}},
			"daemon": map[string]any{
				"enabled":        true,
				"autoStart":      true,
				"idleTimeoutSec": 300,
			},
		}
		b, _ := json.MarshalIndent(raw, "", "  ")
		if err := os.WriteFile(p.ConfigFile, b, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(p)
		if err != nil {
			t.Fatalf("v%d omitted-flags Load: %v", srcVer, err)
		}
		if cfg.Daemon.OwnMCP || cfg.Daemon.OwnDataPlane {
			t.Fatalf("v%d migration flipped omitted flags to true: %+v", srcVer, cfg.Daemon)
		}
	}
}

func TestWorkspaceManifestV9RejectsBelowV6MigratesV6V7V8AndActiveOverlay(t *testing.T) {
	for _, oldVer := range []string{"0", "1", "2", "3", "4", "5", "6", "7"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(`{"schemaVersion":`+oldVer+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadWorkspaceManifestV9(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%s LoadWorkspaceManifestV9 expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
		if err := MigrateWorkspaceFileV9(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%s MigrateWorkspaceFileV9 expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
	}

	// ActiveOverlay valid & invalid checks.
	if mf, needsMig, err := ParseWorkspaceManifestV9([]byte(`{"schemaVersion":9,"name":"ov-app","activeOverlay":"staging","overlays":{"staging":{"env":"staging"}}}`)); err != nil || needsMig || mf.ActiveOverlay != "staging" {
		t.Fatalf("expected valid v9 activeOverlay, got mf=%+v needsMig=%v err=%v", mf, needsMig, err)
	}
	if _, _, err := ParseWorkspaceManifestV9([]byte(`{"schemaVersion":9,"name":"bad-ov","activeOverlay":"../evil"}`)); err == nil {
		t.Fatal("expected traversal activeOverlay rejected")
	}

	// Lossless v8 -> v9 auto-migration with 0600 backup (v7 retired in v12).
	for _, srcVer := range []string{"8"} {
		dir := t.TempDir()
		raw := `{"schemaVersion":` + srcVer + `,"name":"demo","domain":"demo.test","overlays":{"local":{"env":"dev","safeMode":true}}}`
		if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		m, needsMig, err := LoadWorkspaceManifestV9(dir)
		if err != nil || !needsMig || m == nil || m.SchemaVersion != WorkspaceSchemaVersionV9 {
			t.Fatalf("v%s LoadWorkspaceManifestV9: m=%+v needsMig=%v err=%v", srcVer, m, needsMig, err)
		}
		if err := MigrateWorkspaceFileV9(dir); err != nil {
			t.Fatalf("v%s MigrateWorkspaceFileV9: %v", srcVer, err)
		}
		mAfter, needsMigAfter, err := LoadWorkspaceManifestV9(dir)
		if err != nil || needsMigAfter || mAfter.SchemaVersion != 9 || mAfter.Name != "demo" {
			t.Fatalf("v%s after migrate: m=%+v needsMig=%v err=%v", srcVer, mAfter, needsMigAfter, err)
		}
		entries, _ := os.ReadDir(dir)
		foundBak := false
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".dev0.v"+srcVer+".") && strings.HasSuffix(e.Name(), ".bak.json") {
				foundBak = true
				if runtime.GOOS != "windows" {
					info, _ := e.Info()
					if info.Mode().Perm() != 0o600 {
						t.Fatalf("backup %s mode = %o, want 0600", e.Name(), info.Mode().Perm())
					}
				}
			}
		}
		if !foundBak {
			t.Fatalf("expected .dev0.v%s.*.bak.json backup", srcVer)
		}
	}
}
