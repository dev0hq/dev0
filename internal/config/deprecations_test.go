package config

import (
	"os"
	"strings"
	"testing"
)

func TestCheckConfigDeprecations(t *testing.T) {
	t.Run("v3 config emits deprecation notice", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":3,"ui":{"theme":"dark"},"proxy":{"engine":"nginx"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 1 {
			t.Fatalf("expected 1 notice, got %+v", notices)
		}
		n := notices[0]
		if n.Code != "CONFIG_SCHEMA_V3_DEPRECATED" || n.DeprecatedSince != "v4.0.0" || n.RemoveIn != "v8.0.0" {
			t.Fatalf("unexpected notice: %+v", n)
		}
		if !strings.Contains(n.MigrationHint, "schemaVersion 6") {
			t.Fatalf("expected migration hint mentioning schemaVersion 6, got %q", n.MigrationHint)
		}
	})

	t.Run("v4 config without legacy network.webServer has zero notices", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":4,"network":{"tld":"test"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 0 {
			t.Fatalf("expected 0 notices, got %+v", notices)
		}
	})

	t.Run("v4 config with leftover network.webServer emits consolidation notice", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":4,"network":{"webServer":"nginx"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 1 || notices[0].Code != "CONFIG_NETWORK_WEBSERVER_DEPRECATED" || notices[0].RemoveIn != "v8.0.0" {
			t.Fatalf("expected CONFIG_NETWORK_WEBSERVER_DEPRECATED RemoveIn v8.0.0, got %+v", notices)
		}
	})
}

func TestCheckWorkspaceDeprecations(t *testing.T) {
	v3Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":3,"name":"legacy"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v3: %v", err)
	}
	if len(v3Notices) != 1 || v3Notices[0].Code != "WORKSPACE_SCHEMA_V3_DEPRECATED" || v3Notices[0].RemoveIn != "v8.0.0" {
		t.Fatalf("unexpected v3 workspace notices: %+v", v3Notices)
	}

	v4Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":4,"name":"modern"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v4: %v", err)
	}
	if len(v4Notices) != 0 {
		t.Fatalf("expected 0 notices for v4 workspace, got %+v", v4Notices)
	}
}

func TestCheckLockfileDeprecations(t *testing.T) {
	v1Notices, err := CheckLockfileDeprecations([]byte(`{"version":1,"runtimes":{}}`))
	if err != nil {
		t.Fatalf("CheckLockfileDeprecations v1: %v", err)
	}
	if len(v1Notices) != 1 || v1Notices[0].Code != "LOCKFILE_V1_DEPRECATED" || v1Notices[0].RemoveIn != "v8.0.0" {
		t.Fatalf("unexpected v1 lockfile notices: %+v", v1Notices)
	}

	v2Notices, err := CheckLockfileDeprecations([]byte(`{"version":2,"runtimes":{}}`))
	if err != nil {
		t.Fatalf("CheckLockfileDeprecations v2: %v", err)
	}
	if len(v2Notices) != 0 {
		t.Fatalf("expected 0 notices for v2 lockfile, got %+v", v2Notices)
	}
}

func TestValidateFileSurfacesV3DeprecationNotice(t *testing.T) {
	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ConfigFile, []byte(`{"schemaVersion":3,"ui":{"theme":"dark"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := ValidateFile(paths)
	if err != nil || !rep.Valid || !rep.NeedsMigrate {
		t.Fatalf("unexpected report: rep=%+v err=%v", rep, err)
	}
	if len(rep.Deprecations) != 1 || rep.Deprecations[0].Code != "CONFIG_SCHEMA_V3_DEPRECATED" {
		t.Fatalf("expected v3 deprecation notice on ValidateFile, got %+v", rep.Deprecations)
	}
}
