package config

import (
	"os"
	"strings"
	"testing"
)

func TestCheckConfigDeprecations(t *testing.T) {
	t.Run("v2 config emits v4 removal deprecation notice", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":2,"ui":{"theme":"dark"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 1 {
			t.Fatalf("expected 1 notice, got %+v", notices)
		}
		n := notices[0]
		if n.Code != "CONFIG_SCHEMA_V2_DEPRECATED" || n.RemoveIn != "v4.0.0" || n.DeprecatedSince != "v3.4.0" {
			t.Fatalf("unexpected notice: %+v", n)
		}
		if !strings.Contains(n.MigrationHint, "schemaVersion 3") {
			t.Fatalf("expected migration hint mentioning schemaVersion 3, got %q", n.MigrationHint)
		}
	})

	t.Run("v3 config with matching webServer and proxy.engine has zero notices", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":3,"network":{"webServer":"native"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 0 {
			t.Fatalf("expected 0 notices, got %+v", notices)
		}
	})

	t.Run("v3 config with diverging network.webServer emits consolidation notice", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":3,"network":{"webServer":"nginx"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 1 || notices[0].Code != "CONFIG_NETWORK_WEBSERVER_DEPRECATED" {
			t.Fatalf("expected CONFIG_NETWORK_WEBSERVER_DEPRECATED, got %+v", notices)
		}
	})
}

func TestCheckWorkspaceDeprecations(t *testing.T) {
	v2Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":2,"name":"legacy"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v2: %v", err)
	}
	if len(v2Notices) != 1 || v2Notices[0].Code != "WORKSPACE_SCHEMA_V2_DEPRECATED" || v2Notices[0].RemoveIn != "v4.0.0" {
		t.Fatalf("unexpected v2 workspace notices: %+v", v2Notices)
	}

	v3Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":3,"name":"modern"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v3: %v", err)
	}
	if len(v3Notices) != 0 {
		t.Fatalf("expected 0 notices for v3 workspace, got %+v", v3Notices)
	}
}

func TestValidateFileSurfacesV2DeprecationNotice(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, []byte(`{"schemaVersion":2,"ui":{"theme":"dark"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate {
		t.Fatalf("unexpected report: rep=%+v err=%v", rep, err)
	}
	if len(rep.Deprecations) != 1 || rep.Deprecations[0].Code != "CONFIG_SCHEMA_V2_DEPRECATED" {
		t.Fatalf("expected v2 deprecation notice on ValidateFile, got %+v", rep.Deprecations)
	}
}
