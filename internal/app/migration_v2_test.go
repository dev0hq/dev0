package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestLegacyV2ConfigAutoMigratesToV4(t *testing.T) {
	baseDir := filepath.Join(t.TempDir(), "dev0")
	paths, err := config.ResolvePaths(baseDir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs: %v", err)
	}

	v2Raw := []byte(`{
  "schemaVersion": 2,
  "ui": {"theme": "dark"},
  "network": {"bindAddress": "127.0.0.1", "webServer": "caddy"}
}`)
	if err := fsutil.WriteAtomicTemp(paths.BaseDir, "v2-config-*.tmp", paths.ConfigFile, v2Raw, 0o600); err != nil {
		t.Fatalf("write v2 config.json: %v", err)
	}

	rep, err := config.ValidateFile(paths)
	if err != nil || !rep.Valid || rep.SchemaVersion != 2 || !rep.NeedsMigrate {
		t.Fatalf("expected ValidateFile valid+needsMigrate for v2, got rep=%+v err=%v", rep, err)
	}

	cfg, err := config.Load(paths)
	if err != nil {
		t.Fatalf("Load v2 config: %v", err)
	}
	if cfg.SchemaVersion != config.CurrentSchemaVersion {
		t.Fatalf("expected schemaVersion %d, got %d", config.CurrentSchemaVersion, cfg.SchemaVersion)
	}
	if cfg.Proxy.Engine != "caddy" || cfg.WebServer != "caddy" {
		t.Fatalf("expected caddy preserved, got proxy.engine=%q webServer=%q", cfg.Proxy.Engine, cfg.WebServer)
	}
	entries, err := os.ReadDir(paths.BaseDir)
	if err != nil {
		t.Fatal(err)
	}
	var foundBackup bool
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "config.v2.") && strings.HasSuffix(e.Name(), ".bak.json") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected config.v2.*.bak.json backup file in %s", paths.BaseDir)
	}
}

func quoteJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal json string: %v", err)
	}
	return string(b)
}
