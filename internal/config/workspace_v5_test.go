package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceManifestV5RetiredAndOverlayHelpers(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"v5 rejected", `{"schemaVersion":5,"name":"v5-app"}`},
		{"v4 rejected", `{"schemaVersion":4,"name":"v4-app","domain":"v4.test"}`},
		{"v3 rejected", `{"schemaVersion":3,"name":"old"}`},
		{"v2 rejected", `{"schemaVersion":2,"name":"old"}`},
		{"v1 rejected", `{"schemaVersion":1,"name":"old"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := ParseWorkspaceManifestV5([]byte(tc.raw)); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
				t.Fatalf("expected upgrade via v11.x error for %s, got %v", tc.raw, err)
			}
		})
	}

	if err := (WorkspaceOverlay{DBConnID: "mysql://user:secret@host/db"}).Validate(); err == nil {
		t.Fatal("expected inline credential in overlay rejected")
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

	dir := t.TempDir()
	wsPath := filepath.Join(dir, WorkspaceManifestFilename)
	if err := os.WriteFile(wsPath, []byte(`{"schemaVersion":5,"name":"mig-app","domain":"mig.test"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MigrateWorkspaceFileV5(dir); err == nil || !strings.Contains(err.Error(), "upgrade via v11.x") {
		t.Fatalf("expected MigrateWorkspaceFileV5 to reject v5, got %v", err)
	}
}
