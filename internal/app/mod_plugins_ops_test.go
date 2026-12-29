package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/plugins"
)

func TestPluginsAutoStartSHAVerifiedAndTamperFailClosed(t *testing.T) {
	mod, baseDir := setupPluginsTestModule(t)
	_, entryPath, _ := writeTestPluginBinary(t, baseDir, "auto-plug", []string{plugins.CapUIPanel})

	// Unapproved plugin cannot enable autoStart.
	if err := mod.api.SetPluginAutoStart("auto-plug", true); err == nil {
		t.Fatal("expected SetPluginAutoStart(true) to reject unapproved plugin")
	}

	if _, err := mod.api.ApprovePlugin("auto-plug"); err != nil {
		t.Fatalf("ApprovePlugin: %v", err)
	}
	if err := mod.api.SetPluginAutoStart("auto-plug", true); err != nil {
		t.Fatalf("SetPluginAutoStart: %v", err)
	}

	// Start() launches verified autoStart plugin.
	mod.Start(context.Background())
	list, err := mod.api.ListPlugins()
	if err != nil || len(list) != 1 || !list[0].Running || !list[0].AutoStart {
		t.Fatalf("expected auto-plug running with autoStart=true, got %+v err=%v", list, err)
	}
	if err := mod.api.StopPlugin("auto-plug"); err != nil {
		t.Fatalf("StopPlugin: %v", err)
	}

	// Tamper binary on disk -> Start() MUST fail closed and NOT run it.
	if err := os.WriteFile(entryPath, []byte("tampered-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	mod.Start(context.Background())
	list, err = mod.api.ListPlugins()
	if err != nil || len(list) != 1 || list[0].Running || list[0].DigestOK {
		t.Fatalf("expected tampered auto-start plugin to fail closed, got %+v err=%v", list, err)
	}
}

func TestPluginsUninstallRegistryDiffAndBookmarks(t *testing.T) {
	mod, baseDir := setupPluginsTestModule(t)
	_, _, binBytes := writeTestPluginBinary(t, baseDir, "upd-plug", []string{plugins.CapDBDriver})
	if _, err := mod.api.ApprovePlugin("upd-plug"); err != nil {
		t.Fatalf("ApprovePlugin: %v", err)
	}

	// Build a local loopback registry index with an updated version of upd-plug and a pack.
	packBytes := []byte(`{"id":"starter-pack","name":"Starter Pack","version":"1.0.0"}`)
	packSum := sha256.Sum256(packBytes)
	packHex := hex.EncodeToString(packSum[:])

	binSum := sha256.Sum256(binBytes)
	binHex := hex.EncodeToString(binSum[:])

	regPub, regPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	prevRegKey := plugins.OfficialRegistryPublicKey
	plugins.OfficialRegistryPublicKey = hex.EncodeToString(regPub)
	t.Cleanup(func() { plugins.OfficialRegistryPublicKey = prevRegKey })

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			signed, _ := plugins.SignRegistryIndex(plugins.RegistryIndex{
				SchemaVersion: 1,
				Name:          "Test Registry",
				Entries: []plugins.RegistryEntry{
					{
						ID:           "upd-plug",
						Name:         "Fixture Plugin",
						Kind:         plugins.RegistryKindPlugin,
						Version:      "2.0.0",
						Capabilities: []string{plugins.CapDBDriver, plugins.CapUIPanel},
						DownloadURL:  srv.URL + "/upd-plug.exe",
						SHA256:       binHex,
					},
					{
						ID:          "starter-pack",
						Name:        "Starter Pack",
						Kind:        plugins.RegistryKindPack,
						Version:     "1.0.0",
						DownloadURL: srv.URL + "/starter-pack.json",
						SHA256:      packHex,
					},
				},
			}, regPriv)
			_ = json.NewEncoder(w).Encode(signed)
		case "/upd-plug.exe":
			_, _ = w.Write(binBytes)
		case "/starter-pack.json":
			_, _ = w.Write(packBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// CheckRegistryUpdates detects v1.0.0 -> v2.0.0 and added capability ui:panel.
	statuses, err := mod.api.CheckRegistryUpdates(srv.URL + "/index.json")
	if err != nil || len(statuses) != 2 {
		t.Fatalf("CheckRegistryUpdates: statuses=%+v err=%v", statuses, err)
	}
	if !statuses[0].Installed || !statuses[0].UpdateAvailable || len(statuses[0].AddedCapabilities) != 1 {
		t.Fatalf("unexpected update diff for upd-plug: %+v", statuses[0])
	}

	// UpdateFromRegistry revokes old approval and installs v2.0.0 unapproved.
	res, err := mod.api.UpdateFromRegistry(statuses[0].Entry)
	if err != nil || res.Approved || res.Version != "2.0.0" {
		t.Fatalf("UpdateFromRegistry: res=%+v err=%v", res, err)
	}
	list, _ := mod.api.ListPlugins()
	if len(list) != 1 || list[0].Approved || list[0].Manifest.Version != "2.0.0" {
		t.Fatalf("expected updated plugin unapproved at v2.0.0, got %+v", list)
	}

	// Install pack & uninstall both plugin and pack.
	if _, err := mod.api.InstallFromRegistry(statuses[1].Entry); err != nil {
		t.Fatalf("InstallFromRegistry pack: %v", err)
	}
	if err := mod.api.UninstallPack("starter-pack"); err != nil {
		t.Fatalf("UninstallPack: %v", err)
	}
	if err := mod.api.UninstallPlugin("upd-plug"); err != nil {
		t.Fatalf("UninstallPlugin: %v", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, plugins.PluginsDirName, "upd-plug")); !os.IsNotExist(err) {
		t.Fatalf("expected plugin directory deleted")
	}

	// Registry bookmarks CRUD + Official preset.
	preset := mod.api.OfficialRegistryPreset()
	if preset.URL != plugins.OfficialRegistryURL || !preset.Official {
		t.Fatalf("unexpected official preset: %+v", preset)
	}
	bm, err := mod.api.SaveRegistryBookmark("Local Test", srv.URL+"/index.json")
	if err != nil {
		t.Fatalf("SaveRegistryBookmark: %v", err)
	}
	bms, err := mod.api.ListRegistryBookmarks()
	if err != nil || len(bms) != 1 || bms[0].URL != srv.URL+"/index.json" {
		t.Fatalf("ListRegistryBookmarks: %+v err=%v", bms, err)
	}
	if err := mod.api.DeleteRegistryBookmark(bm.ID); err != nil {
		t.Fatalf("DeleteRegistryBookmark: %v", err)
	}
}
