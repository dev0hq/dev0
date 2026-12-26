package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceManifestV8RejectsBelowV5AndMigratesV5V6V7(t *testing.T) {
	for _, oldVer := range []string{"0", "1", "2", "3", "4"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(`{"schemaVersion":`+oldVer+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadWorkspaceManifestV8(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v8.x") {
			t.Fatalf("v%s LoadWorkspaceManifestV8 expected upgrade-via-v8.x error, got %v", oldVer, err)
		}
		if err := MigrateWorkspaceFileV8(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v8.x") {
			t.Fatalf("v%s MigrateWorkspaceFileV8 expected upgrade-via-v8.x error, got %v", oldVer, err)
		}
	}

	for _, srcVer := range []string{"5", "6", "7"} {
		dir := t.TempDir()
		raw := `{"schemaVersion":` + srcVer + `,"name":"demo","domain":"demo.test","overlays":{"local":{"env":"dev","safeMode":true}}}`
		if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		m, needsMig, err := LoadWorkspaceManifestV8(dir)
		if err != nil || !needsMig || m == nil || m.SchemaVersion != WorkspaceSchemaVersionV8 {
			t.Fatalf("v%s LoadWorkspaceManifestV8: m=%+v needsMig=%v err=%v", srcVer, m, needsMig, err)
		}
		if err := MigrateWorkspaceFileV8(dir); err != nil {
			t.Fatalf("v%s MigrateWorkspaceFileV8: %v", srcVer, err)
		}
		mAfter, needsMigAfter, err := LoadWorkspaceManifestV8(dir)
		if err != nil || needsMigAfter || mAfter.SchemaVersion != 8 || mAfter.Name != "demo" {
			t.Fatalf("v%s after migrate: m=%+v needsMig=%v err=%v", srcVer, mAfter, needsMigAfter, err)
		}
		entries, _ := os.ReadDir(dir)
		foundBak := false
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".dev0.v"+srcVer+".") && strings.HasSuffix(e.Name(), ".bak.json") {
				foundBak = true
			}
		}
		if !foundBak {
			t.Fatalf("expected .dev0.v%s.*.bak.json backup", srcVer)
		}
	}
}
