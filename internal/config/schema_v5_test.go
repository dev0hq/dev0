package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestSchemaV5RejectedInV10(t *testing.T) {
	p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	payload := `{"schemaVersion":5,"ui":{"theme":"light"},"network":{"bindAddress":"127.0.0.1"},"proxy":{"engine":"caddy","httpPort":80,"httpsPort":443}}`
	if err := fsutil.WriteAtomicTemp(p.BaseDir, "seed-*.tmp", p.ConfigFile, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep, err := ValidateFile(p); err == nil || rep.Valid || !strings.Contains(rep.Error, "upgrade via v10.x") {
		t.Fatalf("expected v5 ValidateFile rejected with upgrade via v10.x, got rep=%+v err=%v", rep, err)
	}
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "upgrade via v10.x") {
		t.Fatalf("expected v5 Load rejected with upgrade via v10.x, got %v", err)
	}
}

func TestSchemaV5OverlayAndWindowSyncRoundTrip(t *testing.T) {
	p, err := ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(p)
	cfg.WindowSync = WindowSyncConfig{Enabled: false, SyncActiveWorkspace: false}
	cfg.ActiveOverlay = "staging"
	if err := Validate(cfg); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(p)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if reloaded.ActiveOverlay != "staging" || reloaded.WindowSync.Enabled || reloaded.WindowSync.SyncActiveWorkspace {
		t.Fatalf("round-trip mismatch: overlay=%q windowSync=%+v", reloaded.ActiveOverlay, reloaded.WindowSync)
	}
	cfg.ActiveOverlay = "../evil"
	if err := Validate(cfg); err == nil {
		t.Fatal("expected invalid activeOverlay to fail Validate")
	}
	if _, err := json.Marshal(cfg); err != nil {
		t.Fatal(err)
	}
}
