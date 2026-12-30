package config

import (
	"path/filepath"
	"testing"
)

func FuzzConfigSchemaV9(f *testing.F) {
	f.Add(`{"schemaVersion":9,"ui":{"theme":"dark","density":"compact","fontSize":13},"daemon":{"enabled":true,"ownMCP":true,"ownDataPlane":true},"overrides":{"keybindings":{"palette":"Ctrl+K"}}}`)
	f.Add(`{"schemaVersion":8,"daemon":{"enabled":true,"ownDataPlane":false}}`)
	f.Add(`{"schemaVersion":7,"ui":{"theme":"light"},"proxy":{"engine":"native"}}`)
	f.Add(`{"schemaVersion":6,"mcp":{"enabled":true,"mode":"read-only"}}`)
	f.Add(`{"schemaVersion":5,"network":{"tld":"test"}}`)
	f.Add(`{"schemaVersion":0}`)
	f.Add(`{"schemaVersion":9,"overrides":{"keybindings":null}}`)
	f.Add(`{bad json`)

	paths, err := ResolvePaths(filepath.Join(f.TempDir(), "cfg"))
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
			if dErr != nil {
				return
			}
			normalizeConfigV9(&cfg)
			_ = validateConfigV9(cfg)
			_ = Validate(cfg)
			if out, mErr := marshalConfigV9(cfg); mErr == nil {
				if _, rErr := decodeConfigV9(out, paths); rErr != nil {
					t.Fatalf("marshalConfigV9 round-trip decode failed: %v", rErr)
				}
			}
		case ver >= 6 && ver <= 8:
			cfg, mErr := migrateConfigToV9(data, ver, paths)
			if mErr != nil {
				return
			}
			if cfg.SchemaVersion != CurrentSchemaVersion {
				t.Fatalf("migrated config schemaVersion = %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
			}
			preserveOmittedDaemonFlags(data, &cfg, "ownMCP", "ownDataPlane")
			normalizeConfigV9(&cfg)
			_ = Validate(cfg)
		case ver < 6:
			if _, mErr := migrateConfigToV9(data, ver, paths); mErr == nil {
				t.Fatalf("expected legacy schemaVersion %d to be rejected", ver)
			}
		}
	})
}

func FuzzWorkspaceManifestV9(f *testing.F) {
	f.Add(`{"schemaVersion":9,"name":"app","domain":"app.test","runtime":"php","activeOverlay":"staging","overlays":{"staging":{"env":"staging","safeMode":true}}}`)
	f.Add(`{"schemaVersion":9,"name":"bad-ov","activeOverlay":"bad\nname"}`)
	f.Add(`{"schemaVersion":8,"name":"v8","domain":"v8.test","worktree":{"redisPrefix":"wt:{branch}:"}}`)
	f.Add(`{"schemaVersion":7,"name":"v7","domain":"v7.test","worktree":{"promptOnPrClose":true}}`)
	f.Add(`{"schemaVersion":6,"name":"v6","domain":"v6.test","queriesDir":".dev0/queries"}`)
	f.Add(`{"schemaVersion":5,"name":"v5","domain":"v5.test"}`)
	f.Add(`{"schemaVersion":-1}`)
	f.Add(`{"schemaVersion":10}`)

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 32768 {
			return
		}
		data := []byte(raw)
		_, _ = CheckWorkspaceDeprecations(data)
		m, _, err := ParseWorkspaceManifestV9(data)
		if err != nil || m == nil {
			return
		}
		if m.SchemaVersion != WorkspaceSchemaVersionV9 {
			t.Fatalf("parsed workspace schemaVersion = %d, want %d", m.SchemaVersion, WorkspaceSchemaVersionV9)
		}
		if vErr := m.Validate(); vErr != nil {
			t.Fatalf("ParseWorkspaceManifestV9 returned invalid manifest: %v", vErr)
		}
		v8 := m.ToV8()
		if v8 == nil {
			t.Fatalf("ToV8 returned nil")
		}
		adapted := AdaptWorkspaceManifestV8(*v8)
		if aErr := adapted.Validate(); aErr != nil {
			t.Fatalf("AdaptWorkspaceManifestV8(*ToV8()) failed Validate: %v", aErr)
		}
	})
}
