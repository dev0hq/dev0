package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServicePresetsValidAndSeparateFromBuiltIns(t *testing.T) {
	builtIns := BuiltInServices()
	if len(builtIns) != 6 {
		t.Fatalf("expected BuiltInServices to stay at 6 defaults, got %d", len(builtIns))
	}
	builtInSet := make(map[string]struct{}, len(builtIns))
	for _, b := range builtIns {
		builtInSet[b.ID] = struct{}{}
	}

	presets := ServicePresets()
	wantIDs := []string{"caddy", "meilisearch", "minio", "mongodb", "apache"}
	if len(presets) != len(wantIDs) {
		t.Fatalf("expected %d presets, got %d", len(wantIDs), len(presets))
	}

	seen := make(map[string]struct{}, len(presets))
	seenPorts := make(map[int]string)
	for _, p := range presets {
		if !slices.Contains(wantIDs, p.ID) {
			t.Fatalf("unexpected preset ID %q", p.ID)
		}
		if _, dup := seen[p.ID]; dup {
			t.Fatalf("duplicate preset ID %q", p.ID)
		}
		seen[p.ID] = struct{}{}
		if _, conflict := builtInSet[p.ID]; conflict {
			t.Fatalf("preset %q must not collide with built-in service", p.ID)
		}
		if p.BuiltIn {
			t.Fatalf("preset %q must have BuiltIn=false", p.ID)
		}
		if !p.Enabled {
			t.Fatalf("preset %q must have Enabled=true", p.ID)
		}
		if len(p.DefaultPorts) == 0 {
			t.Fatalf("preset %q missing DefaultPorts", p.ID)
		}
		if len(p.LogPaths) == 0 {
			t.Fatalf("preset %q missing LogPaths", p.ID)
		}
		if len(p.ArgsTemplate) == 0 {
			t.Fatalf("preset %q missing ArgsTemplate", p.ID)
		}
		if p.HealthProbe == "" {
			t.Fatalf("preset %q missing HealthProbe", p.ID)
		}
		if err := p.Validate(); err != nil {
			t.Fatalf("preset %q failed validation: %v", p.ID, err)
		}
		for _, port := range p.DefaultPorts {
			if prev, exists := seenPorts[port]; exists {
				t.Fatalf("preset %q port %d collides with preset %q", p.ID, port, prev)
			}
			seenPorts[port] = p.ID
		}
	}

	// Ensure returned slice contains fresh copies.
	presets[0].DefaultPorts[0] = 12345
	if ServicePresets()[0].DefaultPorts[0] == 12345 {
		t.Fatal("ServicePresets must return fresh cloned manifests")
	}
}

func TestInstallServicePresetWritesAtomicManifest(t *testing.T) {
	dir := t.TempDir()
	servicesDir := filepath.Join(dir, "services.d")

	mf, err := InstallServicePreset(servicesDir, "meilisearch")
	if err != nil {
		t.Fatalf("InstallServicePreset(meilisearch): %v", err)
	}
	if mf.ID != "meilisearch" || mf.BuiltIn || !mf.Enabled {
		t.Fatalf("unexpected installed preset: %+v", mf)
	}
	dest := filepath.Join(servicesDir, "meilisearch.json")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("expected %s to exist: %v", dest, err)
	}

	// Must load cleanly alongside BuiltInServices without changing built-ins count.
	loaded, err := LoadServiceManifests(servicesDir)
	if err != nil {
		t.Fatalf("LoadServiceManifests: %v", err)
	}
	if len(loaded) != len(BuiltInServices())+1 {
		t.Fatalf("expected %d manifests after install, got %d", len(BuiltInServices())+1, len(loaded))
	}
	found := false
	for _, m := range loaded {
		if m.ID == "meilisearch" && !m.BuiltIn && m.Enabled {
			found = true
		}
	}
	if !found {
		t.Fatal("installed meilisearch preset not found in LoadServiceManifests output")
	}

	// Case-insensitive trimmed ID works and normalizes cleanly.
	caddy, err := InstallServicePreset(servicesDir, "  Caddy ")
	if err != nil {
		t.Fatalf("InstallServicePreset(Caddy): %v", err)
	}
	if caddy.ID != "caddy" {
		t.Fatalf("expected normalized id caddy, got %q", caddy.ID)
	}

	// Leftover temp files must not exist.
	entries, err := os.ReadDir(servicesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "meilisearch.json" && e.Name() != "caddy.json" {
			t.Fatalf("unexpected file in services.d: %s", e.Name())
		}
	}
}

func TestInstallServicePresetRejectsInvalidUnknownBuiltInAndTraversal(t *testing.T) {
	servicesDir := t.TempDir()
	cases := []struct {
		name string
		id   string
	}{
		{"empty", ""},
		{"whitespace", "   "},
		{"unknown", "elasticsearch"},
		{"builtin nginx", "nginx"},
		{"builtin php", "php"},
		{"builtin mysql", "mysql"},
		{"builtin postgres", "postgres"},
		{"builtin redis", "redis"},
		{"builtin mailpit", "mailpit"},
		{"dotdot", ".."},
		{"unix traversal", "../caddy"},
		{"win traversal", `..\caddy`},
		{"nested path", "sub/caddy"},
		{"embedded dotdot", "caddy..json"},
		{"nul byte", "caddy\x00"},
		{"uppercase invalid chars", "caddy!"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := InstallServicePreset(servicesDir, tc.id); err == nil {
				t.Fatalf("expected error for preset id %q", tc.id)
			}
		})
	}

	entries, err := os.ReadDir(servicesDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no files written on rejected installs, found %d", len(entries))
	}

	// Refuse overwriting a symlink target.
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(servicesDir, "caddy.json")
	if err := os.Symlink(outside, linkPath); err == nil {
		if _, err := InstallServicePreset(servicesDir, "caddy"); err == nil {
			t.Fatal("expected symlink overwrite to be rejected")
		}
	}
}
