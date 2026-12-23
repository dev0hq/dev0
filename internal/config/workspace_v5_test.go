package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkspaceManifestV5ParseAndMigrate(t *testing.T) {
	cases := []struct {
		name        string
		raw         string
		wantMigrate bool
		wantErr     bool
	}{
		{
			name:        "v2 auto-adapts",
			raw:         `{"schemaVersion":2,"name":"v2-app","runtimes":{"php":"8.3"}}`,
			wantMigrate: true,
		},
		{
			name:        "v3 auto-adapts",
			raw:         `{"schemaVersion":3,"name":"v3-app","services":["mysql"]}`,
			wantMigrate: true,
		},
		{
			name:        "v4 auto-adapts",
			raw:         `{"schemaVersion":4,"name":"v4-app","domain":"v4.test"}`,
			wantMigrate: true,
		},
		{
			name:        "v5 valid overlays",
			raw:         `{"schemaVersion":5,"name":"v5-app","overlays":{"local":{"env":"local","dbConnId":"db-local"},"prod":{"env":"production","dbConnId":"db-prod","safeMode":true,"sshTunnels":["bastion"]}}}`,
			wantMigrate: false,
		},
		{
			name:    "v1 rejected",
			raw:     `{"schemaVersion":1,"name":"old"}`,
			wantErr: true,
		},
		{
			name:    "v6 rejected",
			raw:     `{"schemaVersion":6,"name":"future"}`,
			wantErr: true,
		},
		{
			name:    "overlay with inline credential rejected",
			raw:     `{"schemaVersion":5,"name":"bad","overlays":{"prod":{"dbConnId":"mysql://user:secret@host/db"}}}`,
			wantErr: true,
		},
		{
			name:    "invalid overlay name rejected",
			raw:     `{"schemaVersion":5,"name":"bad","overlays":{"../escape":{"env":"dev"}}}`,
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mf, needMig, err := ParseWorkspaceManifestV5([]byte(tc.raw))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got mf=%+v", mf)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if needMig != tc.wantMigrate {
				t.Fatalf("needsMigration want %v got %v", tc.wantMigrate, needMig)
			}
			if mf.SchemaVersion != WorkspaceSchemaVersionV5 {
				t.Fatalf("expected schemaVersion 5, got %d", mf.SchemaVersion)
			}
		})
	}

	if !IsProdOverlay("prod", WorkspaceOverlay{Env: "local"}) {
		t.Fatal("expected prod name recognized as prod overlay")
	}
	if !IsProdOverlay("main", WorkspaceOverlay{Env: "production"}) {
		t.Fatal("expected production env recognized as prod overlay")
	}
	if IsProdOverlay("staging", WorkspaceOverlay{Env: "staging"}) {
		t.Fatal("did not expect staging classified as prod")
	}

	// File migration creates backup and upgrades to v5.
	dir := t.TempDir()
	wsPath := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(wsPath, []byte(`{"schemaVersion":4,"name":"mig-app","domain":"mig.test"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigrateWorkspaceFileV5(dir); err != nil {
		t.Fatalf("MigrateWorkspaceFileV5: %v", err)
	}
	baks, err := filepath.Glob(filepath.Join(dir, ".dev0.v4.*.bak.json"))
	if err != nil || len(baks) != 1 {
		t.Fatalf("expected 1 v4 backup, got %v err=%v", baks, err)
	}
	loaded, needMig, err := LoadWorkspaceManifestV5(dir)
	if err != nil || needMig || loaded == nil || loaded.SchemaVersion != 5 || loaded.Name != "mig-app" {
		t.Fatalf("unexpected loaded v5 manifest: mf=%+v needMig=%v err=%v", loaded, needMig, err)
	}
}
