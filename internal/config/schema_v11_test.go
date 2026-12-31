package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigSchemaV11DefaultsMigrationAndRejection(t *testing.T) {
	p, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	def := Defaults(p)
	if def.SchemaVersion != CurrentSchemaVersion || CurrentSchemaVersion != 11 {
		t.Fatalf("expected CurrentSchemaVersion=11, got %d (const=%d)", def.SchemaVersion, CurrentSchemaVersion)
	}
	if !def.Daemon.OwnMCP || !def.Daemon.OwnDataPlane {
		t.Fatalf("expected fresh defaults ownMCP=true ownDataPlane=true, got %+v", def.Daemon)
	}

	// Reject legacy <= v7 with explicit upgrade-via-v11.x error.
	for _, oldVer := range []int{7, 6, 5, 4, 3, 2, 1} {
		raw := `{"schemaVersion":` + string(rune('0'+oldVer)) + `,"ui":{"theme":"dark"}}`
		if err := os.WriteFile(p.ConfigFile, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(p); err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via v11.x") {
			t.Fatalf("expected upgrade-via-v11.x error for config v%d, got %v", oldVer, err)
		}
		if rep, err := ValidateFile(p); err == nil || rep.Valid || !strings.Contains(strings.ToLower(rep.Error), "upgrade via v11.x") {
			t.Fatalf("expected ValidateFile upgrade-via-v11.x error for config v%d, got rep=%+v err=%v", oldVer, rep, err)
		}
	}

	// Migrate v10 -> v11 preserving proxy.engine and explicit false flags.
	v10Dir := t.TempDir()
	vp, _ := ResolvePaths(v10Dir)
	_ = vp.EnsureDirs()
	v10Raw := `{"schemaVersion":10,"ui":{"theme":"light"},"proxy":{"engine":"caddy","httpPort":8080,"httpsPort":8443},"daemon":{"enabled":true,"ownMCP":false,"ownDataPlane":false},"activeOverlay":"staging"}`
	if err := os.WriteFile(vp.ConfigFile, []byte(v10Raw), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(vp)
	if err != nil || !rep.Valid || !rep.NeedsMigrate || rep.SchemaVersion != 10 {
		t.Fatalf("ValidateFile v10 unexpected: rep=%+v err=%v", rep, err)
	}
	loaded, err := Load(vp)
	if err != nil {
		t.Fatalf("Load v10 migration failed: %v", err)
	}
	if loaded.SchemaVersion != 11 || loaded.Proxy.Engine != "caddy" || loaded.Daemon.OwnMCP || loaded.Daemon.OwnDataPlane || loaded.ActiveOverlay != "staging" {
		t.Fatalf("unexpected migrated v11 config: %+v", loaded)
	}
}

func TestWorkspaceManifestV11MigrationProjectionAndRejection(t *testing.T) {
	if WorkspaceSchemaVersionV11 != 11 || WorkspaceSchemaVersionMin != 8 {
		t.Fatalf("unexpected workspace constants: cur=%d min=%d", WorkspaceSchemaVersionV11, WorkspaceSchemaVersionMin)
	}
	for _, oldVer := range []string{"7", "6", "5", "4"} {
		if _, _, err := ParseWorkspaceManifestV11([]byte(`{"schemaVersion":` + oldVer + `,"name":"old"}`)); err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via v11.x") {
			t.Fatalf("expected v%s workspace rejected with upgrade-via-v11.x hint, got %v", oldVer, err)
		}
	}

	dir := t.TempDir()
	wsPath := filepath.Join(dir, WorkspaceManifestFilename)
	v10Raw := `{"schemaVersion":10,"name":"demo","domain":"demo.test","activeOverlay":"staging","overlays":{"staging":{"services":["redis"]}}}`
	if err := os.WriteFile(wsPath, []byte(v10Raw), 0o644); err != nil {
		t.Fatal(err)
	}
	m, needsMig, err := LoadWorkspaceManifestV11(dir)
	if err != nil || !needsMig || m.SchemaVersion != 11 || m.ActiveOverlay != "staging" {
		t.Fatalf("LoadWorkspaceManifestV11 v10 unexpected: m=%+v needsMig=%v err=%v", m, needsMig, err)
	}
	if err := MigrateWorkspaceFileV11(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFileV11: %v", err)
	}
	// Verify v11 projects cleanly through v10, v9, and v8 loaders.
	if m10, nm, err := LoadWorkspaceManifestV10(dir); err != nil || nm || m10.SchemaVersion != 10 || m10.ActiveOverlay != "staging" {
		t.Fatalf("LoadWorkspaceManifestV10 projection failed: m=%+v nm=%v err=%v", m10, nm, err)
	}
	if m9, nm, err := LoadWorkspaceManifestV9(dir); err != nil || nm || m9.SchemaVersion != 9 || m9.ActiveOverlay != "staging" {
		t.Fatalf("LoadWorkspaceManifestV9 projection failed: m=%+v nm=%v err=%v", m9, nm, err)
	}
	if m8, nm, err := LoadWorkspaceManifestV8(dir); err != nil || nm || m8.SchemaVersion != 8 || m8.Name != "demo" {
		t.Fatalf("LoadWorkspaceManifestV8 projection failed: m=%+v nm=%v err=%v", m8, nm, err)
	}
}
