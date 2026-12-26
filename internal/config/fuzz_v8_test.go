package config

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzConfigSchemaV7(f *testing.F) {
	seeds := []string{
		`{"schemaVersion":6,"ui":{"theme":"dark","density":"compact"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":80,"httpsPort":443},"windowSync":{"enabled":true},"activeOverlay":"staging","worktrees":{"maxActive":10,"autoCleanup":true}}`,
		`{"schemaVersion":5,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":8080,"httpsPort":8443},"safety":{"safeModeDefault":false}}`,
		`{"schemaVersion":4,"daemon":{"enabled":true,"ownProxy":false,"ownTunnels":true,"ownScheduler":false}}`,
		`{"schemaVersion":7,"daemon":{"enabled":true,"ownMCP":true,"ownPTY":true}}`,
		`{"schemaVersion":3,"ui":{"theme":"dark"}}`,
		`{"schemaVersion":7,"overrides":{"keybindings":"invalid"}}`,
		`{"schemaVersion":7,"mcp":{"enabled":true,"port":19876}}`,
		`{`,
		``,
	}
	for _, s := range seeds {
		f.Add(s, 6)
	}
	f.Add(`{"schemaVersion":7,"name":"wt","worktree":{"redisPrefix":"wt_{{slug}}_","postCreate":["echo hi"],"preTeardown":["echo bye"],"promptOnPrClose":true}}`, 7)
	f.Add(`{"schemaVersion":7,"name":"bad","worktree":{"redisPrefix":"bad*glob"}}`, 7)
	f.Add(`{"schemaVersion":5,"ui":{"theme":"dark"}}`, 5)
	f.Add(`{"schemaVersion":4,"ui":{"theme":"dark"}}`, 4)
	f.Add(`{"schemaVersion":3,"ui":{"theme":"dark"}}`, 3)

	p, _ := ResolvePaths(filepath.Join(os.TempDir(), "dev0-fuzz-config-v7"))
	f.Fuzz(func(t *testing.T, raw string, ver int) {
		if len(raw) > 64<<10 {
			return
		}
		data := []byte(raw)
		if ver == CurrentSchemaVersion {
			cfg, err := decodeConfigV7(data, p)
			if err == nil && validateConfigV7(cfg) == nil {
				cp := cfg.Clone()
				normalizeConfigV7(&cp)
				if out, merr := marshalConfigV7(cp); merr == nil {
					if _, derr := decodeConfigV7(out, p); derr != nil {
						t.Fatalf("decodeConfigV7 failed to round-trip: %v", derr)
					}
				}
			}
		} else {
			cfg, err := migrateConfigToV7(data, ver, p)
			if err == nil {
				if ver < 4 {
					t.Fatalf("migrateConfigToV7 accepted legacy schemaVersion %d", ver)
				}
				if cfg.SchemaVersion != CurrentSchemaVersion {
					t.Fatalf("migrateConfigToV7 produced schemaVersion %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
				}
				if validateConfigV7(cfg) == nil {
					out, merr := marshalConfigV7(cfg)
					if merr != nil {
						t.Fatalf("marshalConfigV7 failed on validated migrated config: %v", merr)
					}
					if _, derr := decodeConfigV7(out, p); derr != nil {
						t.Fatalf("decodeConfigV7 failed to round-trip migrated config: %v", derr)
					}
				}
			}
		}
		if m, _, err := ParseWorkspaceManifestV7(data); err == nil && m != nil {
			_ = m.Validate()
			_ = m.ToV6()
		}
	})
}
