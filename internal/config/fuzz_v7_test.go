package config

import (
	"os"
	"path/filepath"
	"testing"
)

func FuzzConfigSchemaV6(f *testing.F) {
	f.Add(`{"schemaVersion":6,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native","httpPort":80,"httpsPort":443},"daemon":{"enabled":true,"ownProxy":true,"ownTunnels":false,"ownScheduler":true},"worktrees":{"baseDir":"","domainSuffix":"wt.test","autoCloneDb":true,"autoCleanup":true,"maxActive":10},"mcp":{"policy":{"allowNonProdSessionRules":true,"maxSessionRuleTtlMin":60,"auditExportMaxRows":1000}}}`, 6)
	f.Add(`{"schemaVersion":5,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":80,"httpsPort":443},"windowSync":{"enabled":false},"activeOverlay":"staging"}`, 5)
	f.Add(`{"schemaVersion":4,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"native"},"daemon":{"enabled":false}}`, 4)
	f.Add(`{"schemaVersion":3,"ui":{"theme":"dark"},"network":{"bindAddress":"127.0.0.1","webServer":"apache"},"safety":{"safeModeDefault":false}}`, 3)
	f.Add(`{"schemaVersion":2}`, 2)
	f.Add(`{"schemaVersion":6,"worktrees":{"baseDir":"\\\\evil\\share","domainSuffix":"../x","maxActive":999}}`, 6)
	f.Add(`{`, 6)
	f.Add(``, 6)

	p, _ := ResolvePaths(filepath.Join(os.TempDir(), "dev0-fuzz-nonexistent"))
	f.Fuzz(func(t *testing.T, raw string, ver int) {
		data := []byte(raw)
		if ver == 6 {
			cfg, err := decodeConfigV6(data, p)
			if err == nil {
				_ = validateConfigV6(cfg)
				cp := cfg.Clone()
				normalizeConfigV6(&cp)
				_, _ = marshalConfigV6(cp)
			}
		} else {
			cfg, err := migrateConfigToV6(data, ver, p)
			if err == nil && ver >= 4 {
				_ = validateConfigV6(cfg)
			}
		}
		// Also fuzz .dev0.json v6 workspace manifest parser.
		if m, _, err := ParseWorkspaceManifestV6(data); err == nil && m != nil {
			_ = m.Validate()
			_ = m.ToV5()
		}
	})
}
