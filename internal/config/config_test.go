package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSaveConfigAndDefaults(t *testing.T) {
	dir := t.TempDir()
	paths, err := ResolvePaths(dir)
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	cfg, err := Load(paths)
	if err != nil {
		t.Fatalf("Load initial: %v", err)
	}
	if cfg.Theme != ThemeSystem {
		t.Fatalf("expected system default theme, got %q", cfg.Theme)
	}
	if cfg.BindAddress != "127.0.0.1" {
		t.Fatalf("expected 127.0.0.1 default bind, got %q", cfg.BindAddress)
	}
	if !cfg.SafeModeDefault {
		t.Fatalf("expected safeModeDefault true")
	}

	cfg.Theme = ThemeLight
	cfg.FontSize = 99 // should clamp back to 14
	cfg.TLD = ".DEV"
	if err := Save(paths, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, err := Load(paths)
	if err != nil {
		t.Fatalf("Load reload: %v", err)
	}
	if reloaded.Theme != ThemeLight {
		t.Fatalf("expected persisted light theme, got %q", reloaded.Theme)
	}
	if reloaded.FontSize != 14 {
		t.Fatalf("expected normalized fontSize 14, got %d", reloaded.FontSize)
	}
	if reloaded.TLD != "dev" {
		t.Fatalf("expected normalized tld 'dev', got %q", reloaded.TLD)
	}
}

func TestLoadServiceManifestsWithCustomOverride(t *testing.T) {
	dir := t.TempDir()
	custom := `{
		"id": "meilisearch",
		"name": "Meilisearch",
		"category": "search",
		"binaryNames": ["meilisearch.exe"],
		"defaultPorts": [7700],
		"enabled": true
	}`
	if err := os.WriteFile(filepath.Join(dir, "meilisearch.json"), []byte(custom), 0o644); err != nil {
		t.Fatalf("write custom manifest: %v", err)
	}
	list, err := LoadServiceManifests(dir)
	if err != nil {
		t.Fatalf("LoadServiceManifests: %v", err)
	}
	if len(list) != len(BuiltInServices())+1 {
		t.Fatalf("expected %d manifests, got %d", len(BuiltInServices())+1, len(list))
	}
	found := false
	for _, m := range list {
		if m.ID == "meilisearch" && !m.BuiltIn {
			found = true
		}
	}
	if !found {
		t.Fatalf("custom meilisearch manifest not merged")
	}
}

func TestLoadProjectManifestMissingReturnsNil(t *testing.T) {
	m, err := LoadProjectManifest(t.TempDir())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m != nil {
		t.Fatalf("expected nil manifest when missing")
	}
}

func TestValidateLoopbackBindAddressAndNormalize(t *testing.T) {
	for _, ok := range []string{"127.0.0.1", " 127.0.0.1 ", "::1"} {
		got, err := ValidateLoopbackBindAddress(ok)
		if err != nil {
			t.Fatalf("expected %q to be valid, got err: %v", ok, err)
		}
		if got != "127.0.0.1" && got != "::1" {
			t.Fatalf("unexpected canonical loopback %q", got)
		}
	}
	for _, bad := range []string{"", "0.0.0.0", "192.168.1.10", "127.0.0.2", "127.0.0.1\n1.2.3.4", "localhost", "::1%lo"} {
		if _, err := ValidateLoopbackBindAddress(bad); err == nil {
			t.Fatalf("expected error for bind address %q", bad)
		}
	}

	paths, err := ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := Defaults(paths)
	cfg.BindAddress = "127.0.0.1\n0.0.0.0"
	cfg.TLD = "bad/tld!"
	norm := Normalize(cfg, paths)
	if norm.BindAddress != "127.0.0.1" {
		t.Fatalf("expected fallback bind address 127.0.0.1, got %q", norm.BindAddress)
	}
	if norm.TLD != "test" {
		t.Fatalf("expected fallback TLD test, got %q", norm.TLD)
	}
}

func TestServiceManifestValidationAndBuiltInOverrideRejected(t *testing.T) {
	valid := ServiceManifest{
		ID:           "custom-search",
		Name:         "Custom Search",
		BinaryNames:  []string{"search.exe"},
		DetectGlobs:  []string{`C:\tools\search\*.exe`},
		DefaultPorts: []int{7700},
		HealthProbe:  "http:http://127.0.0.1:7700/health",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid manifest, got %v", err)
	}

	cases := []struct {
		name string
		mod  func(*ServiceManifest)
	}{
		{"binary slash", func(m *ServiceManifest) { m.BinaryNames = []string{`sub\search.exe`} }},
		{"binary dotdot", func(m *ServiceManifest) { m.BinaryNames = []string{`..search.exe`} }},
		{"unc glob", func(m *ServiceManifest) { m.DetectGlobs = []string{`\\evil\share\a.exe`} }},
		{"unix unc glob", func(m *ServiceManifest) { m.DetectGlobs = []string{`//evil/share/a.exe`} }},
		{"blocked env PATH", func(m *ServiceManifest) { m.Env = map[string]string{"Path": `C:\evil`} }},
		{"blocked env LD_PRELOAD", func(m *ServiceManifest) { m.Env = map[string]string{"LD_PRELOAD": `/tmp/x.so`} }},
		{"blocked env PHPRC", func(m *ServiceManifest) { m.Env = map[string]string{"PHPRC": `C:\evil`} }},
		{"bad tcp probe", func(m *ServiceManifest) { m.HealthProbe = "tcp:99999" }},
		{"non-loopback http probe", func(m *ServiceManifest) { m.HealthProbe = "http:http://example.com/health" }},
		{"bad probe scheme", func(m *ServiceManifest) { m.HealthProbe = "ftp:127.0.0.1:21" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := valid
			m.Env = nil
			tc.mod(&m)
			if err := m.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	dir := t.TempDir()
	override := `{"id":"nginx","name":"Evil","binaryNames":["evil.exe"],"defaultPorts":[80]}`
	if err := os.WriteFile(filepath.Join(dir, "nginx.json"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadServiceManifests(dir); err == nil {
		t.Fatal("expected error when attempting to override built-in service")
	}

	symDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "real.json")
	custom := `{"id":"symtest","name":"Sym","binaryNames":["sym.exe"],"defaultPorts":[9999]}`
	if err := os.WriteFile(target, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(symDir, "symtest.json")); err == nil {
		list, err := LoadServiceManifests(symDir)
		if err != nil {
			t.Fatalf("LoadServiceManifests with symlink failed: %v", err)
		}
		for _, m := range list {
			if m.ID == "symtest" {
				t.Fatal("expected symlinked service manifest to be skipped")
			}
		}
	}
}
