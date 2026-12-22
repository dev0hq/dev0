package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestLegacyV2ConfigRejectedWithUpgradeGuidance(t *testing.T) {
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

	if _, err := config.Load(paths); err == nil || !strings.Contains(err.Error(), "upgrade through v3.4.x first") {
		t.Fatalf("expected v2 rejection with v3.4.x upgrade guidance, got %v", err)
	}

	rep, err := config.ValidateFile(paths)
	if err == nil || rep.Valid || !strings.Contains(rep.Error, "upgrade through v3.4.x first") {
		t.Fatalf("expected ValidateFile rejection for v2, got rep=%+v err=%v", rep, err)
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
