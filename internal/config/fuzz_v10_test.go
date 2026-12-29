package config

import (
	"path/filepath"
	"testing"
)

func FuzzConfigSchemaV8(f *testing.F) {
	f.Add(`{"schemaVersion":8,"ui":{"theme":"dark","density":"compact","fontSize":13},"daemon":{"enabled":true,"ownDataPlane":false}}`)
	f.Add(`{"schemaVersion":7,"ui":{"theme":"light"},"proxy":{"engine":"native"}}`)
	f.Add(`{"schemaVersion":6,"mcp":{"enabled":true,"mode":"read-only"}}`)
	f.Add(`{"schemaVersion":5,"network":{"tld":"test"}}`)
	f.Add(`{"schemaVersion":4}`)
	f.Add(`{"schemaVersion":99}`)
	f.Add(`{invalid`)

	base := f.TempDir()
	paths, err := ResolvePaths(filepath.Join(base, "cfg"))
	if err != nil {
		f.Fatal(err)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 32768 {
			return
		}
		data := []byte(raw)
		ver, err := peekSchemaVersion(data)
		if err != nil {
			return
		}
		_, _ = CheckConfigDeprecations(data)
		switch {
		case ver == CurrentSchemaVersion:
			cfg, dErr := decodeConfigV9(data, paths)
			if dErr == nil {
				_ = Validate(cfg)
			}
		case ver >= 6 && ver <= 8:
			cfg, mErr := migrateConfigToV9(data, ver, paths)
			if mErr == nil {
				if cfg.SchemaVersion != CurrentSchemaVersion {
					t.Fatalf("migrated config schemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
				}
				_ = Validate(cfg)
			}
		case ver < 6:
			if _, mErr := migrateConfigToV9(data, ver, paths); mErr == nil {
				t.Fatalf("expected version %d to be rejected", ver)
			}
		}
	})
}

func FuzzWorkspaceManifestV8(f *testing.F) {
	f.Add(`{"schemaVersion":8,"name":"app","domain":"app.test","runtime":"php","worktree":{"redisPrefix":"wt:{branch}:","postCreate":["echo ok"]}}`)
	f.Add(`{"schemaVersion":7,"name":"v7","domain":"v7.test","worktree":{"redisPrefix":"dev:","promptOnPrClose":true}}`)
	f.Add(`{"schemaVersion":6,"name":"v6","domain":"v6.test","overlays":{"prod":{"env":"production","safeMode":true}}}`)
	f.Add(`{"schemaVersion":5,"name":"v5","domain":"v5.test"}`)
	f.Add(`{"schemaVersion":4,"name":"legacy"}`)
	f.Add(`{"schemaVersion":9}`)

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 32768 {
			return
		}
		data := []byte(raw)
		_, _ = CheckWorkspaceDeprecations(data)
		m, _, err := ParseWorkspaceManifestV8(data)
		if err != nil || m == nil {
			return
		}
		if m.SchemaVersion != WorkspaceSchemaVersionV8 {
			t.Fatalf("parsed workspace schemaVersion = %d, want %d", m.SchemaVersion, WorkspaceSchemaVersionV8)
		}
		if vErr := m.Validate(); vErr != nil {
			t.Fatalf("ParseWorkspaceManifestV8 returned invalid manifest: %v", vErr)
		}
	})
}
