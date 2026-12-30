package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceManifestV8RejectsBelowV6AndMigratesV6V7(t *testing.T) {
	for _, oldVer := range []string{"0", "1", "2", "3", "4", "5", "6", "7"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(`{"schemaVersion":`+oldVer+`}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadWorkspaceManifestV8(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%s LoadWorkspaceManifestV8 expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
		if err := MigrateWorkspaceFileV8(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
			t.Fatalf("v%s MigrateWorkspaceFileV8 expected upgrade-via-v11.x error, got %v", oldVer, err)
		}
	}

	dir := t.TempDir()
	raw := `{"schemaVersion":8,"name":"demo","domain":"demo.test","overlays":{"local":{"env":"dev","safeMode":true}}}`
	if err := os.WriteFile(filepath.Join(dir, WorkspaceManifestFilename), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	m, needsMig, err := LoadWorkspaceManifestV8(dir)
	if err != nil || needsMig || m == nil || m.SchemaVersion != WorkspaceSchemaVersionV8 || m.Name != "demo" {
		t.Fatalf("v8 LoadWorkspaceManifestV8: m=%+v needsMig=%v err=%v", m, needsMig, err)
	}
}
