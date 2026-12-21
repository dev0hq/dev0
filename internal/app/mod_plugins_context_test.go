package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/plugins"
	"github.com/dev0hq/dev0/internal/services"
	"github.com/dev0hq/dev0/internal/store"
	"github.com/dev0hq/dev0/internal/vhosts"
)

func writeFakePlugin(t *testing.T, baseDir, id string, caps []string) string {
	t.Helper()
	pDir := filepath.Join(baseDir, plugins.PluginsDirName, id)
	if err := os.MkdirAll(pDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("#!/bin/sh\nexit 0\n")
	if err := os.WriteFile(filepath.Join(pDir, "entry.bin"), payload, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])
	manifest := plugins.PluginManifest{
		ID:           id,
		Name:         "Test " + id,
		Version:      "1.0.0",
		Entry:        "entry.bin",
		SHA256:       hexSum,
		Capabilities: caps,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pDir, plugins.ManifestFileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return hexSum
}

func TestPluginsScopedReadContextSnapshotsAndCLI(t *testing.T) {
	baseDir := t.TempDir()
	db, err := store.Open(filepath.Join(baseDir, "dev0.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer func() { _ = db.Close() }()

	bus := NewEventBus()
	logBuf := logs.NewRingBuffer(100)
	logBuf.Append("app", "info", "started with token=ghp_1234567890abcdefghijklmnop1234567890")
	logsMod := NewLogsModule(logBuf)
	pluginsMod := NewPluginsModule()
	if err := db.ApplyModuleMigrations("plugins", pluginsMod.Migrations()); err != nil {
		t.Fatalf("apply migrations: %v", err)
	}

	var manifestReloads atomic.Int32
	deps := Deps{
		Paths: config.Paths{BaseDir: baseDir},
		DB:    db,
		Bus:   bus,
		Log:   func(_, _, _ string) {},
		ListSites: func() []vhosts.Site {
			return []vhosts.Site{{Name: "shop", Domain: "shop.test", Path: "/srv/shop", Runtime: "php", TLSEnabled: true}}
		},
		ListServiceStatuses: func() []services.ServiceStatus {
			return []services.ServiceStatus{{ID: "mysql", Name: "MySQL", Status: "running", ActivePort: 3306, PID: 123}}
		},
		ReloadManifests: func() error {
			manifestReloads.Add(1)
			return nil
		},
	}
	host := NewModuleHost(deps)
	deps.Host = host
	if err := host.Register(logsMod); err != nil {
		t.Fatalf("register logs: %v", err)
	}
	if err := host.Register(pluginsMod); err != nil {
		t.Fatalf("register plugins: %v", err)
	}
	if err := logsMod.Init(deps); err != nil {
		t.Fatal(err)
	}
	if err := pluginsMod.Init(deps); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pluginsMod.Close() }()

	shaSitesOnly := writeFakePlugin(t, baseDir, "sites-reader", []string{plugins.CapReadSites})
	shaAllRead := writeFakePlugin(t, baseDir, "full-reader", []string{plugins.CapReadSites, plugins.CapReadServices, plugins.CapReadLogs})
	shaNoRead := writeFakePlugin(t, baseDir, "panel-only", []string{plugins.CapUIPanel})

	cliRun := pluginsMod.CLICommands()[0].Run

	// 1. CLI approve must fail closed without --sha256 or with wrong sha256.
	if _, err := cliRun([]string{"approve", "sites-reader"}); err == nil {
		t.Fatalf("expected CLI approve without --sha256 to fail")
	}
	if _, err := cliRun([]string{"approve", "sites-reader", "--sha256", strings.Repeat("0", 64)}); err == nil {
		t.Fatalf("expected CLI approve with mismatched --sha256 to fail")
	}
	if _, err := cliRun([]string{"approve", "sites-reader", "--sha256", shaSitesOnly}); err != nil {
		t.Fatalf("expected CLI approve with exact --sha256 to succeed: %v", err)
	}
	if _, err := cliRun([]string{"approve", "full-reader", "--sha256=" + shaAllRead}); err != nil {
		t.Fatalf("approve full-reader: %v", err)
	}
	if _, err := cliRun([]string{"approve", "panel-only", "--sha256", shaNoRead}); err != nil {
		t.Fatalf("approve panel-only: %v", err)
	}

	// 2. Scoped snapshot: sites-reader gets ONLY sites, zero services/logs.
	snap1, err := pluginsMod.api.GetPluginContextSnapshot("sites-reader")
	if err != nil {
		t.Fatalf("GetPluginContextSnapshot(sites-reader): %v", err)
	}
	if len(snap1.Sites) != 1 || snap1.Sites[0].Domain != "shop.test" {
		t.Fatalf("expected 1 site in snapshot, got %+v", snap1.Sites)
	}
	if len(snap1.Services) != 0 || len(snap1.Logs) != 0 {
		t.Fatalf("expected ungranted services/logs omitted, got %+v", snap1)
	}

	// 3. Full reader gets redacted logs + sites + services.
	snap2, err := pluginsMod.api.GetPluginContextSnapshot("full-reader")
	if err != nil {
		t.Fatalf("GetPluginContextSnapshot(full-reader): %v", err)
	}
	if len(snap2.Sites) != 1 || len(snap2.Services) != 1 || len(snap2.Logs) == 0 {
		t.Fatalf("expected sites, services, and logs populated, got %+v", snap2)
	}
	if strings.Contains(snap2.Logs[0].Message, "ghp_1234567890") {
		t.Fatalf("expected log snapshot secret redacted, got %q", snap2.Logs[0].Message)
	}

	// 4. Plugin without read:* is denied context snapshot.
	if _, err := pluginsMod.api.GetPluginContextSnapshot("panel-only"); !errors.Is(err, ErrPluginCapabilityDenied) {
		t.Fatalf("expected ErrPluginCapabilityDenied for panel-only, got %v", err)
	}

	// 5. CLI revoke + uninstall.
	if _, err := cliRun([]string{"revoke", "panel-only"}); err != nil {
		t.Fatalf("CLI revoke failed: %v", err)
	}
	if _, err := cliRun([]string{"uninstall", "panel-only"}); err != nil {
		t.Fatalf("CLI uninstall failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, plugins.PluginsDirName, "panel-only")); !os.IsNotExist(err) {
		t.Fatalf("expected uninstalled plugin dir removed, err=%v", err)
	}

	// 6. Tier A pack reload surfaces per-file errors & notifies ServicesModule + HTTPModule.
	packsDir := filepath.Join(baseDir, plugins.PacksDirName)
	if err := os.MkdirAll(packsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(packsDir, "valid.json"), []byte(`{"id":"ok-pack","name":"OK","httpTemplates":[{"id":"t1","name":"Ping","method":"GET","url":"http://127.0.0.1:8000"}]}`), 0o600)
	_ = os.WriteFile(filepath.Join(packsDir, "bad.json"), []byte(`{"id":"bad","exec":"boom"}`), 0o600)

	var packsEvents, httpEvents atomic.Int32
	unsub1 := Subscribe(bus, "plugins:packs-reloaded", func(_ PacksReloadEvent) { packsEvents.Add(1) })
	unsub2 := Subscribe(bus, "http:packs-reloaded", func(_ PacksReloadEvent) { httpEvents.Add(1) })
	defer unsub1()
	defer unsub2()

	reloadRes, err := pluginsMod.api.ReloadPacks()
	if err != nil {
		t.Fatalf("ReloadPacks failed: %v", err)
	}
	if len(reloadRes.Packs) != 1 || len(reloadRes.Errors) != 1 {
		t.Fatalf("expected 1 valid pack + 1 parse error, got %+v", reloadRes)
	}
	if manifestReloads.Load() != 1 || packsEvents.Load() != 1 || httpEvents.Load() != 1 {
		t.Fatalf("expected reload notifications (manifests=%d packsEv=%d httpEv=%d)", manifestReloads.Load(), packsEvents.Load(), httpEvents.Load())
	}
}
