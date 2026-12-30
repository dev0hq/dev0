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
		if !strings.Contains(n.MigrationHint, "schemaVersion 6+") {
			t.Fatalf("expected migration hint mentioning schemaVersion 6+, got %q", n.MigrationHint)
		}
	})

	t.Run("v4 config emits forward v9 deprecation notice", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":4,"network":{"tld":"test"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 1 || notices[0].Code != "CONFIG_SCHEMA_V4_DEPRECATED" || notices[0].RemoveIn != "v9.0.0" {
			t.Fatalf("expected CONFIG_SCHEMA_V4_DEPRECATED RemoveIn v9.0.0, got %+v", notices)
		}
	})

	t.Run("v11 canonical config has zero deprecation notices", func(t *testing.T) {
		paths, err := ResolvePaths(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		raw, err := marshalConfigV11(Defaults(paths))
		if err != nil {
			t.Fatal(err)
		}
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 0 {
			t.Fatalf("expected 0 notices for canonical v11 config, got %+v", notices)
		}
	})

	t.Run("v7 config with flat mirrors emits v7 and mirror deprecation notices", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":7,"mcpEnabled":true,"webServer":"nginx","network":{"webServer":"nginx"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		got := make(map[string]string, len(notices))
		for _, n := range notices {
			got[n.Code] = n.RemoveIn
		}
		if got["CONFIG_SCHEMA_V7_DEPRECATED"] != "v12.0.0" {
			t.Fatalf("missing CONFIG_SCHEMA_V7_DEPRECATED v12.0.0 in %+v", notices)
		}
		if got["CONFIG_FLAT_MCP_ENABLED_DEPRECATED"] != "v9.0.0" {
			t.Fatalf("missing CONFIG_FLAT_MCP_ENABLED_DEPRECATED v9.0.0 in %+v", notices)
		}
		if got["CONFIG_FLAT_WEBSERVER_DEPRECATED"] != "v9.0.0" {
			t.Fatalf("missing CONFIG_FLAT_WEBSERVER_DEPRECATED v9.0.0 in %+v", notices)
		}
		if got["CONFIG_NETWORK_WEBSERVER_DEPRECATED"] != "v8.0.0" {
			t.Fatalf("missing CONFIG_NETWORK_WEBSERVER_DEPRECATED v8.0.0 in %+v", notices)
		}
	})

	t.Run("v4 config with leftover network.webServer emits v4 and consolidation notices", func(t *testing.T) {
		raw := []byte(`{"schemaVersion":4,"network":{"webServer":"nginx"},"proxy":{"engine":"native"}}`)
		notices, err := CheckConfigDeprecations(raw)
		if err != nil {
			t.Fatalf("CheckConfigDeprecations: %v", err)
		}
		if len(notices) != 2 || notices[0].Code != "CONFIG_SCHEMA_V4_DEPRECATED" || notices[1].Code != "CONFIG_NETWORK_WEBSERVER_DEPRECATED" {
			t.Fatalf("expected v4 + CONFIG_NETWORK_WEBSERVER_DEPRECATED, got %+v", notices)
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

	v4Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":4,"name":"legacy-v4"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v4: %v", err)
	}
	if len(v4Notices) != 1 || v4Notices[0].Code != "WORKSPACE_SCHEMA_V4_DEPRECATED" || v4Notices[0].RemoveIn != "v9.0.0" {
		t.Fatalf("unexpected v4 workspace notices: %+v", v4Notices)
	}

	v7Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":7,"name":"retired-v7"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v7: %v", err)
	}
	if len(v7Notices) != 1 || v7Notices[0].Code != "WORKSPACE_SCHEMA_V7_DEPRECATED" || v7Notices[0].RemoveIn != "v12.0.0" {
		t.Fatalf("unexpected v7 workspace notices: %+v", v7Notices)
	}

	v8Notices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":8,"name":"supported-v8"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v8: %v", err)
	}
	if len(v8Notices) != 0 {
		t.Fatalf("expected 0 notices for v8 workspace, got %+v", v8Notices)
	}
}

func TestV9DeprecationCatalog(t *testing.T) {
	catalog := V9DeprecationNotices()
	want := map[string]bool{
		"CONFIG_SCHEMA_V4_DEPRECATED":         false,
		"WORKSPACE_SCHEMA_V4_DEPRECATED":      false,
		"CONFIG_FLAT_MCP_ENABLED_DEPRECATED":  false,
		"CONFIG_FLAT_WEBSERVER_DEPRECATED":    false,
		"DAEMON_IPC_V6_DEPRECATED":            false,
		"PLUGIN_PROTOCOL_V4_DEPRECATED":       false,
		"CLI_LEGACY_JSON_DEPRECATED":          false,
		"SSH_TRUST_HOST_KEY_DEPRECATED":       false,
		"DB_BACKUP_DEV0ENC1_WRITE_DEPRECATED": false,
	}
	for _, n := range catalog {
		if n.RemoveIn != "v9.0.0" {
			t.Fatalf("expected RemoveIn v9.0.0 for %s, got %q", n.Code, n.RemoveIn)
		}
		if strings.TrimSpace(n.MigrationHint) == "" {
			t.Fatalf("expected non-empty migration hint for %s", n.Code)
		}
		want[n.Code] = true
	}
	for code, seen := range want {
		if !seen {
			t.Fatalf("missing v9.0.0 deprecation notice %s", code)
		}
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

func TestV10DeprecationCatalog(t *testing.T) {
	catalog := V10DeprecationNotices()
	want := map[string]bool{
		"CONFIG_SCHEMA_V5_DEPRECATED":         false,
		"WORKSPACE_SCHEMA_V5_DEPRECATED":      false,
		"DAEMON_IPC_V7_DEPRECATED":            false,
		"PLUGIN_PROTOCOL_V5_DEPRECATED":       false,
		"PLUGIN_UNPINNED_REGISTRY_DEPRECATED": false,
		"MCP_LEGACY_EVENTS_SSE_DEPRECATED":    false,
	}
	for _, n := range catalog {
		if n.RemoveIn != "v10.0.0" {
			t.Fatalf("expected RemoveIn v10.0.0 for %s, got %q", n.Code, n.RemoveIn)
		}
		if strings.TrimSpace(n.MigrationHint) == "" {
			t.Fatalf("expected non-empty migration hint for %s", n.Code)
		}
		want[n.Code] = true
	}
	for code, seen := range want {
		if !seen {
			t.Fatalf("missing v10.0.0 deprecation notice %s", code)
		}
	}

	cfgNotices, err := CheckConfigDeprecations([]byte(`{"schemaVersion":5,"ui":{"theme":"dark"}}`))
	if err != nil {
		t.Fatalf("CheckConfigDeprecations v5: %v", err)
	}
	if len(cfgNotices) != 1 || cfgNotices[0].Code != "CONFIG_SCHEMA_V5_DEPRECATED" || cfgNotices[0].RemoveIn != "v10.0.0" {
		t.Fatalf("expected CONFIG_SCHEMA_V5_DEPRECATED v10.0.0, got %+v", cfgNotices)
	}

	wsNotices, err := CheckWorkspaceDeprecations([]byte(`{"schemaVersion":5,"name":"legacy-v5"}`))
	if err != nil {
		t.Fatalf("CheckWorkspaceDeprecations v5: %v", err)
	}
	if len(wsNotices) != 1 || wsNotices[0].Code != "WORKSPACE_SCHEMA_V5_DEPRECATED" || wsNotices[0].RemoveIn != "v10.0.0" {
		t.Fatalf("expected WORKSPACE_SCHEMA_V5_DEPRECATED v10.0.0, got %+v", wsNotices)
	}
}

func TestValidateFileRejectsV3InV8(t *testing.T) {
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
	if err == nil || rep.Valid || !strings.Contains(rep.Error, "upgrade via v11.x") {
		t.Fatalf("expected v3 rejected with upgrade via v11.x, got rep=%+v err=%v", rep, err)
	}
}
