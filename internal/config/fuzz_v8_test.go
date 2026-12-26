package config

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzMigrateV5ToV6(f *testing.F) {
	seeds := []string{
		`{"schemaVersion":5,"ui":{"theme":"dark","density":"compact"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":80,"httpsPort":443},"windowSync":{"enabled":true},"activeOverlay":"staging"}`,
		`{"schemaVersion":5,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":8080,"httpsPort":8443},"safety":{"safeModeDefault":false}}`,
		`{"schemaVersion":5,"daemon":{"enabled":true,"ownProxy":false,"ownTunnels":true,"ownScheduler":false}}`,
		`{"schemaVersion":5,"overrides":{"keybindings":{"cmd.palette":"Ctrl+K"}}}`,
		`{"schemaVersion":5,"overrides":{"keybindings":"invalid"}}`,
		`{"schemaVersion":5,"mcp":{"enabled":true,"port":19876}}`,
		`{`,
		``,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	p, _ := ResolvePaths(filepath.Join(os.TempDir(), "dev0-fuzz-migrate-v5-v6"))
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 64<<10 {
			return
		}
		cfg, err := migrateConfigToV6([]byte(raw), 5, p)
		if err != nil {
			return
		}
		if cfg.SchemaVersion != CurrentSchemaVersion {
			t.Fatalf("migrateConfigToV6 produced schemaVersion %d, want %d", cfg.SchemaVersion, CurrentSchemaVersion)
		}
		if err := validateConfigV6(cfg); err != nil {
			return
		}
		data, merr := marshalConfigV6(cfg)
		if merr != nil {
			t.Fatalf("marshalConfigV6 failed on validated migrated config: %v", merr)
		}
		if _, derr := decodeConfigV6(data, p); derr != nil {
			t.Fatalf("decodeConfigV6 failed to round-trip migrated config: %v", derr)
		}
	})
}
