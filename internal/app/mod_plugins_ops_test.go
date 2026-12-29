package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

func TestPluginsRegistryTOFUPinningPersistence(t *testing.T) {
	mod, _ := setupPluginsTestModule(t)

	// No global OfficialRegistryPublicKey configured — third-party registry must use SQLite TOFU pinning.
	prevRegKey := plugins.OfficialRegistryPublicKey
	plugins.OfficialRegistryPublicKey = ""
	t.Cleanup(func() { plugins.OfficialRegistryPublicKey = prevRegKey })

	pub1, priv1, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "unsigned":
			_, _ = w.Write([]byte(`{"schemaVersion":1,"name":"Unsigned","entries":[]}`))
		case "signed1":
			signed, _ := plugins.SignRegistryIndex(plugins.RegistryIndex{
				SchemaVersion: 1,
				Name:          "Dev Reg",
				Entries:       []plugins.RegistryEntry{},
			}, priv1)
			_ = json.NewEncoder(w).Encode(signed)
		case "tampered1":
			signed, _ := plugins.SignRegistryIndex(plugins.RegistryIndex{
				SchemaVersion: 1,
				Name:          "Dev Reg",
				Entries:       []plugins.RegistryEntry{},
			}, priv1)
			signed.Name = "Tampered"
			_ = json.NewEncoder(w).Encode(signed)
		case "signed2":
			signed, _ := plugins.SignRegistryIndex(plugins.RegistryIndex{
				SchemaVersion: 1,
				Name:          "Dev Reg",
				Entries:       []plugins.RegistryEntry{},
			}, priv2)
			_ = json.NewEncoder(w).Encode(signed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	regURL := srv.URL + "/index.json"

	// 1. Unsigned index fails closed and must NOT persist a pin row.
	mode = "unsigned"
	if _, err := mod.api.ListPluginRegistry(regURL); !errors.Is(err, plugins.ErrRegistrySignatureMissing) {
		t.Fatalf("expected ErrRegistrySignatureMissing for unsigned registry, got %v", err)
	}
	if bms, err := mod.api.ListRegistryBookmarks(); err != nil || len(bms) != 0 {
		t.Fatalf("expected no bookmarks saved for unsigned index, got %+v err=%v", bms, err)
	}

	// 2. First use of signed third-party registry pins public_key in plugin_registry_bookmarks.
	mode = "signed1"
	if _, err := mod.api.ListPluginRegistry(regURL); err != nil {
		t.Fatalf("expected TOFU first-use ListPluginRegistry to succeed, got %v", err)
	}
	bms, err := mod.api.ListRegistryBookmarks()
	if err != nil || len(bms) != 1 {
		t.Fatalf("expected 1 persisted TOFU bookmark, got %+v err=%v", bms, err)
	}
	wantKeyHex := hex.EncodeToString(pub1)
	if bms[0].PublicKey != wantKeyHex {
		t.Fatalf("expected pinned publicKey=%s, got %q", wantKeyHex, bms[0].PublicKey)
	}

	// 3. Repeat verification via CheckRegistryUpdates succeeds under pinned key.
	if _, err := mod.api.CheckRegistryUpdates(regURL); err != nil {
		t.Fatalf("expected pinned CheckRegistryUpdates to succeed, got %v", err)
	}

	// 4. Tampered signature under pinned key fails closed.
	mode = "tampered1"
	if _, err := mod.api.ListPluginRegistry(regURL); !errors.Is(err, plugins.ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ErrRegistrySignatureInvalid on tampered signature, got %v", err)
	}

	// 5. Key rotation fails closed with ErrRegistryKeyMismatch.
	mode = "signed2"
	if _, err := mod.api.CheckRegistryUpdates(regURL); !errors.Is(err, plugins.ErrRegistryKeyMismatch) {
		t.Fatalf("expected ErrRegistryKeyMismatch on rotated key, got %v", err)
	}

	// 6. SaveRegistryBookmark preserves existing public_key and returns the true persisted ID.
	saved, err := mod.api.SaveRegistryBookmark("Renamed Dev Reg", regURL)
	if err != nil {
		t.Fatalf("SaveRegistryBookmark: %v", err)
	}
	if saved.ID != bms[0].ID || saved.PublicKey != wantKeyHex {
		t.Fatalf("expected SaveRegistryBookmark to preserve ID=%s and key=%s, got %+v", bms[0].ID, wantKeyHex, saved)
	}

	// 7. DeleteRegistryBookmark removes the pin row cleanly.
	if err := mod.api.DeleteRegistryBookmark(saved.ID); err != nil {
		t.Fatalf("DeleteRegistryBookmark: %v", err)
	}
	if bms, err := mod.api.ListRegistryBookmarks(); err != nil || len(bms) != 0 {
		t.Fatalf("expected bookmark removed after delete, got %+v err=%v", bms, err)
	}
}
