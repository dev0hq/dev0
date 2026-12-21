package plugins

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUninstallPluginAndPackSymlinkSafe(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()

	// Real plugin dir can be uninstalled cleanly.
	plugDir := filepath.Join(base, PluginsDirName, "demo-plug")
	if err := os.MkdirAll(plugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plugDir, "plugin.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UninstallPlugin(base, "demo-plug"); err != nil {
		t.Fatalf("UninstallPlugin failed: %v", err)
	}
	if _, err := os.Stat(plugDir); !os.IsNotExist(err) {
		t.Fatalf("expected plugin dir deleted, stat err=%v", err)
	}

	// Real pack file can be uninstalled cleanly.
	packsDir := filepath.Join(base, PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packPath := filepath.Join(packsDir, "demo-pack.json")
	if err := os.WriteFile(packPath, []byte(`{"id":"demo-pack","name":"Demo"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UninstallPack(base, "demo-pack"); err != nil {
		t.Fatalf("UninstallPack failed: %v", err)
	}
	if _, err := os.Stat(packPath); !os.IsNotExist(err) {
		t.Fatalf("expected pack file deleted, stat err=%v", err)
	}

	// Invalid traversal IDs are rejected.
	if err := UninstallPlugin(base, "../outside"); err == nil {
		t.Fatal("expected traversal plugin id rejected")
	}
	if err := UninstallPack(base, "../outside"); err == nil {
		t.Fatal("expected traversal pack id rejected")
	}

	// Symlinked plugin dir and pack file must be refused (when OS allows symlink creation).
	symPlug := filepath.Join(base, PluginsDirName, "sym-plug")
	if err := os.Symlink(outside, symPlug); err == nil {
		if uerr := UninstallPlugin(base, "sym-plug"); uerr == nil {
			t.Fatal("expected symlinked plugin dir uninstall to fail")
		}
		if _, serr := os.Stat(outside); serr != nil {
			t.Fatalf("outside dir must remain untouched: %v", serr)
		}
	}
	outsideFile := filepath.Join(outside, "target.json")
	_ = os.WriteFile(outsideFile, []byte(`{}`), 0o600)
	symPack := filepath.Join(packsDir, "sym-pack.json")
	if err := os.Symlink(outsideFile, symPack); err == nil {
		if uerr := UninstallPack(base, "sym-pack"); uerr == nil {
			t.Fatal("expected symlinked pack file uninstall to fail")
		}
		if _, serr := os.Stat(outsideFile); serr != nil {
			t.Fatalf("outside file must remain untouched: %v", serr)
		}
	}
}

func TestDiffRegistryUpdates(t *testing.T) {
	sha1 := sha256.Sum256([]byte("v1"))
	sha2 := sha256.Sum256([]byte("v2"))
	h1 := hex.EncodeToString(sha1[:])
	h2 := hex.EncodeToString(sha2[:])

	entries := []RegistryEntry{
		{ID: "plug-a", Name: "Plug A", Kind: RegistryKindPlugin, Version: "2.0.0", SHA256: h2, Capabilities: []string{CapDBDriver, CapUIPanel}, DownloadURL: "https://example.com/a"},
		{ID: "pack-b", Name: "Pack B", Kind: RegistryKindPack, Version: "1.1.0", SHA256: h1, DownloadURL: "https://example.com/b.json"},
		{ID: "plug-new", Name: "New", Kind: RegistryKindPlugin, Version: "1.0.0", SHA256: h1, DownloadURL: "https://example.com/n"},
	}
	installedPlugins := []DiscoveredPlugin{
		{Manifest: PluginManifest{ID: "plug-a", Version: "1.0.0", SHA256: h1, Capabilities: []string{CapDBDriver, CapReadLogs}}},
	}
	installedPacks := []Pack{
		{ID: "pack-b", Version: "1.1.0"},
	}

	diff := DiffRegistryUpdates(entries, installedPlugins, installedPacks)
	if len(diff) != 3 {
		t.Fatalf("expected 3 diff entries, got %d", len(diff))
	}
	if !diff[0].Installed || !diff[0].UpdateAvailable || !diff[0].SHAChanged {
		t.Fatalf("expected plug-a update available: %+v", diff[0])
	}
	if !slices.Equal(diff[0].AddedCapabilities, []string{CapUIPanel}) || !slices.Equal(diff[0].RemovedCapabilities, []string{CapReadLogs}) {
		t.Fatalf("unexpected cap diff: added=%v removed=%v", diff[0].AddedCapabilities, diff[0].RemovedCapabilities)
	}
	if !diff[1].Installed || diff[1].UpdateAvailable {
		t.Fatalf("expected pack-b installed up-to-date: %+v", diff[1])
	}
	if diff[2].Installed || diff[2].UpdateAvailable {
		t.Fatalf("expected plug-new not installed: %+v", diff[2])
	}
}
