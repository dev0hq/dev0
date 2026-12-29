package plugins

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func toFileURL(p string) string {
	slash := filepath.ToSlash(p)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	return "file://" + slash
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestValidateRegistryURLGuards(t *testing.T) {
	allowed := []string{
		"https://registry.example.com/index.json",
		"http://127.0.0.1:8080/index.json",
		"http://localhost:9000/index.json",
		"http://[::1]:9000/index.json",
	}
	for _, u := range allowed {
		if _, err := ValidateRegistryURL(u); err != nil {
			t.Fatalf("expected %q to be allowed, got %v", u, err)
		}
	}

	rejected := []string{
		"",
		"http://example.com/index.json",
		"http://169.254.169.254/latest/meta-data",
		"https://user:pass@registry.example.com/index.json",
		"ftp://registry.example.com/index.json",
		"javascript:alert(1)",
		"file://server/share/index.json",
	}
	for _, u := range rejected {
		if _, err := ValidateRegistryURL(u); err == nil {
			t.Fatalf("expected %q to be rejected", u)
		}
	}
}

func TestFetchAndParseRegistryIndex(t *testing.T) {
	// Loopback HTTP server serving a valid index object.
	idx := RegistryIndex{
		SchemaVersion: 1,
		Name:          "Local Test Registry",
		Entries: []RegistryEntry{
			{
				ID:          "demo-pack",
				Name:        "Demo Pack",
				Kind:        RegistryKindPack,
				Version:     "1.0.0",
				DownloadURL: "https://example.com/demo-pack.json",
				SHA256:      strings.Repeat("a", 64),
				Homepage:    "https://example.com",
			},
		},
	}
	idxBytes, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(idxBytes)
		case "/big.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(bytes.Repeat([]byte(" "), MaxRegistryIndexBytes+10))
		case "/redirect-remote":
			http.Redirect(w, r, "http://example.com/evil.json", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Without OfficialRegistryPublicKey configured, FetchRegistryIndex fails closed.
	if _, err := FetchRegistryIndex(context.Background(), srv.URL+"/index.json"); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected unpinned FetchRegistryIndex rejected with ErrRegistrySignatureInvalid, got %v", err)
	}

	// With a pinned Ed25519 key configured, unsigned objects and bare arrays fail with ErrRegistrySignatureMissing.
	origKey := OfficialRegistryPublicKey
	OfficialRegistryPublicKey = strings.Repeat("01", 32)
	defer func() { OfficialRegistryPublicKey = origKey }()

	if _, err := FetchRegistryIndex(context.Background(), srv.URL+"/index.json"); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected unsigned registry rejected by FetchRegistryIndex, got %v", err)
	}

	if _, err := FetchRegistryIndex(context.Background(), srv.URL+"/big.json"); err == nil {
		t.Fatal("expected oversized registry index to be rejected")
	}

	if _, err := FetchRegistryIndex(context.Background(), srv.URL+"/redirect-remote"); err == nil {
		t.Fatal("expected redirect to plain HTTP non-loopback host to be rejected")
	}

	// Local file:// unsigned bare array must be rejected.
	tmpFile := filepath.Join(t.TempDir(), "registry.json")
	arrBytes, err := json.Marshal(idx.Entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmpFile, arrBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := FetchRegistryIndex(context.Background(), toFileURL(tmpFile)); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected bare array file:// registry rejected, got %v", err)
	}

	// Reject unknown fields and pack requesting capabilities via ValidateRegistryEntry.
	if _, err := ParseRegistryIndexJSON([]byte(`[{"id":"p","name":"P","kind":"pack","version":"1.0.0","downloadUrl":"https://example.com/p.json","sha256":"` + strings.Repeat("a", 64) + `","extra":true}]`)); err == nil {
		t.Fatal("expected bare array / unknown field in registry entry to be rejected")
	}
	if err := ValidateRegistryEntry(RegistryEntry{
		ID:           "p",
		Name:         "P",
		Kind:         RegistryKindPack,
		Version:      "1.0.0",
		Capabilities: []string{CapDBDriver},
		DownloadURL:  "https://example.com/p.json",
		SHA256:       strings.Repeat("a", 64),
	}); err == nil {
		t.Fatal("expected pack with capabilities to be rejected")
	}
}

func TestInstallRegistryEntryPackAndPlugin(t *testing.T) {
	baseDir := t.TempDir()

	packBytes := []byte(`{"id":"laravel-starter","name":"Laravel Starter","version":"1.0.0","httpTemplates":[{"id":"up","name":"Up","method":"GET","url":"http://127.0.0.1:8000/up"}]}`)
	binBytes := []byte("fake-plugin-binary-content")
	zipBytes := buildTestPluginZip(t, "mongo-ext", "mongo-ext.exe", binBytes, []string{CapDBDriver, CapUIPanel}, false)
	slipZip := buildTestPluginZip(t, "slip-ext", "slip-ext.exe", binBytes, []string{CapDBDriver}, true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pack.json":
			_, _ = w.Write(packBytes)
		case "/mongo.zip":
			_, _ = w.Write(zipBytes)
		case "/slip.zip":
			_, _ = w.Write(slipZip)
		case "/raw-bin":
			_, _ = w.Write(binBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Wrong SHA-256 must fail and leave nothing installed.
	badPack := RegistryEntry{
		ID:          "laravel-starter",
		Name:        "Laravel Starter",
		Kind:        RegistryKindPack,
		Version:     "1.0.0",
		DownloadURL: srv.URL + "/pack.json",
		SHA256:      strings.Repeat("0", 64),
	}
	if _, err := InstallRegistryEntry(context.Background(), baseDir, badPack); !errors.Is(err, ErrRegistryDigestMismatch) {
		t.Fatalf("expected ErrRegistryDigestMismatch, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, PacksDirName, "laravel-starter.json")); !os.IsNotExist(err) {
		t.Fatalf("expected nothing written on digest mismatch, err=%v", err)
	}

	// 2. Valid pack installs cleanly into packs.d/.
	goodPack := badPack
	goodPack.SHA256 = sha256Hex(packBytes)
	res, err := InstallRegistryEntry(context.Background(), baseDir, goodPack)
	if err != nil || res.Approved || res.Kind != RegistryKindPack {
		t.Fatalf("InstallRegistryEntry pack: res=%+v err=%v", res, err)
	}
	packs, err := LoadPacks(baseDir)
	if err != nil || len(packs) != 1 || packs[0].ID != "laravel-starter" {
		t.Fatalf("LoadPacks after install: packs=%+v err=%v", packs, err)
	}

	// 3. Valid plugin zip installs into plugins.d/<id>/ without approval.
	zipEntry := RegistryEntry{
		ID:           "mongo-ext",
		Name:         "MongoDB Extension",
		Kind:         RegistryKindPlugin,
		Version:      "0.2.0",
		Capabilities: []string{CapDBDriver, CapUIPanel},
		DownloadURL:  srv.URL + "/mongo.zip",
		SHA256:       sha256Hex(zipBytes),
	}
	zipRes, err := InstallRegistryEntry(context.Background(), baseDir, zipEntry)
	if err != nil || zipRes.Approved || zipRes.Kind != RegistryKindPlugin {
		t.Fatalf("InstallRegistryEntry plugin zip: res=%+v err=%v", zipRes, err)
	}
	discovered, err := DiscoverPlugins(baseDir)
	if err != nil || len(discovered) != 1 || discovered[0].Manifest.ID != "mongo-ext" {
		t.Fatalf("DiscoverPlugins after zip install: got=%+v err=%v", discovered, err)
	}

	// 4. Zip-slip archive must be rejected.
	slipEntry := RegistryEntry{
		ID:           "slip-ext",
		Name:         "Slip Extension",
		Kind:         RegistryKindPlugin,
		Version:      "0.1.0",
		Capabilities: []string{CapDBDriver},
		DownloadURL:  srv.URL + "/slip.zip",
		SHA256:       sha256Hex(slipZip),
	}
	if _, err := InstallRegistryEntry(context.Background(), baseDir, slipEntry); err == nil {
		t.Fatal("expected zip-slip archive to be rejected")
	}

	// 5. Capability mismatch between registry entry and archive plugin.json must be rejected.
	mismatchEntry := RegistryEntry{
		ID:           "mongo-ext-2",
		Name:         "Mismatch",
		Kind:         RegistryKindPlugin,
		Version:      "0.2.0",
		Capabilities: []string{CapReadLogs},
		DownloadURL:  srv.URL + "/mongo.zip",
		SHA256:       sha256Hex(zipBytes),
	}
	if _, err := InstallRegistryEntry(context.Background(), baseDir, mismatchEntry); err == nil {
		t.Fatal("expected mismatched archive id/capabilities to be rejected")
	}

	// 6. Raw single binary installs and writes plugin.json without auto-approving.
	rawEntry := RegistryEntry{
		ID:           "raw-helper",
		Name:         "Raw Helper",
		Kind:         RegistryKindPlugin,
		Version:      "1.0.0",
		Capabilities: []string{CapReadSites},
		DownloadURL:  srv.URL + "/raw-bin",
		SHA256:       sha256Hex(binBytes),
	}
	rawRes, err := InstallRegistryEntry(context.Background(), baseDir, rawEntry)
	if err != nil || rawRes.Approved {
		t.Fatalf("InstallRegistryEntry raw bin: res=%+v err=%v", rawRes, err)
	}
	p, err := LoadPluginManifest(rawRes.Path)
	if err != nil {
		t.Fatalf("LoadPluginManifest raw bin: %v", err)
	}
	if err := VerifyPluginBinarySHA256(p.Dir, p.Manifest); err != nil {
		t.Fatalf("VerifyPluginBinarySHA256 raw bin: %v", err)
	}
}

func buildTestPluginZip(t *testing.T, id, entryName string, binBytes []byte, caps []string, includeZipSlip bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	m := PluginManifest{
		ID:           id,
		Name:         "Test Plugin " + id,
		Version:      "0.2.0",
		Entry:        entryName,
		SHA256:       sha256Hex(binBytes),
		Capabilities: caps,
	}
	rawManifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}

	mf, err := zw.Create(ManifestFileName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mf.Write(rawManifest); err != nil {
		t.Fatal(err)
	}
	bf, err := zw.Create(entryName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bf.Write(binBytes); err != nil {
		t.Fatal(err)
	}
	if includeZipSlip {
		sf, err := zw.Create("../evil.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sf.Write([]byte("boom")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
