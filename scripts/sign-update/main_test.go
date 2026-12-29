package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/updater"
	"github.com/wailsapp/wails/v3/pkg/updater/providers/endpoint"
)

type noopHost struct{}

func (noopHost) Emit(string, ...any) bool                              { return true }
func (noopHost) OnEvent(string, func(any)) func()                      { return func() {} }
func (noopHost) OpenWindow(updater.WindowOptions) updater.WindowHandle { return nil }
func (noopHost) Quit()                                                 {}

func TestParsePrivateAndPublicKeys(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privPKCS8, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privPKCS8})
	pubPKIX, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubPKIX})

	// Private key formats: PEM, base64(64-byte), base64(32-byte seed), base64(PKCS#8 DER)
	privCases := []struct {
		name string
		raw  []byte
	}{
		{"pem", privPEM},
		{"b64-raw64", []byte(base64.StdEncoding.EncodeToString(priv))},
		{"b64-seed32", []byte(base64.StdEncoding.EncodeToString(priv.Seed()))},
		{"b64-pkcs8-der", []byte(base64.StdEncoding.EncodeToString(privPKCS8))},
	}
	for _, tc := range privCases {
		t.Run("priv-"+tc.name, func(t *testing.T) {
			got, err := parsePrivateKey(tc.raw)
			if err != nil {
				t.Fatalf("parsePrivateKey(%s): %v", tc.name, err)
			}
			if !got.Equal(priv) {
				t.Fatalf("parsed private key does not match generated key")
			}
		})
	}

	// Public key formats: raw32, b64(raw32), PEM, b64(PKIX DER), b64(PEM)
	pubCases := []struct {
		name string
		raw  []byte
	}{
		{"raw32", pub},
		{"b64-raw32", []byte(base64.StdEncoding.EncodeToString(pub))},
		{"pem", pubPEM},
		{"b64-pkix-der", []byte(base64.StdEncoding.EncodeToString(pubPKIX))},
		{"b64-pem", []byte(base64.StdEncoding.EncodeToString(pubPEM))},
	}
	for _, tc := range pubCases {
		t.Run("pub-"+tc.name, func(t *testing.T) {
			got, err := parsePublicKey(tc.raw)
			if err != nil {
				t.Fatalf("parsePublicKey(%s): %v", tc.name, err)
			}
			if !got.Equal(pub) {
				t.Fatalf("parsed public key does not match generated key")
			}
		})
	}

	// Reject non-Ed25519 keys
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecPubDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parsePublicKey(ecPubDER); err == nil {
		t.Fatal("expected error for ECDSA public key, got nil")
	}
	if _, err := parsePrivateKey([]byte(base64.StdEncoding.EncodeToString(make([]byte, 16)))); err == nil {
		t.Fatal("expected error for 16-byte private key, got nil")
	}
}

func TestBuildAndVerifyManifest_WailsEndpointCompat(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	amd64Name := "dev0-v1.3.0-windows-amd64.exe"
	arm64Name := "dev0-v1.3.0-windows-arm64.exe"
	installerName := "dev0-v1.3.0-windows-amd64-installer.exe"

	amd64Body := []byte("fake-dev0-amd64-binary-payload")
	arm64Body := []byte("fake-dev0-arm64-binary-payload")
	if err := os.WriteFile(filepath.Join(dir, amd64Name), amd64Body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, arm64Name), arm64Body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, installerName), []byte("installer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS.txt"), []byte("sums"), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(dir, "manifest.json")
	files, err := collectArtifacts([]string{dir}, manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("expected 2 portable exe artifacts (skipping installer & txt), got %v", files)
	}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			m, err := buildManifest("1.3.0", "stable", "", srv.URL, files, priv)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(m)
		case "/" + amd64Name:
			_, _ = w.Write(amd64Body)
		case "/" + arm64Name:
			_, _ = w.Write(arm64Body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	m, err := buildManifest("1.3.0", "stable", "", srv.URL, files, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyManifest(m, dir, pub); err != nil {
		t.Fatalf("verifyManifest failed: %v", err)
	}

	// Tampered artifact must fail verification.
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyManifest(m, dir, otherPub); err == nil {
		t.Fatal("expected verification error with wrong public key")
	}

	// Verify exact compatibility with Wails v3.1.0 endpoint provider + updater verifier.
	for _, tc := range []struct {
		arch string
		name string
	}{
		{"amd64", amd64Name},
		{"arm64", arm64Name},
	} {
		t.Run("wails-endpoint-"+tc.arch, func(t *testing.T) {
			prov, err := endpoint.New(endpoint.Config{
				URL:        srv.URL + "/manifest.json",
				HTTPClient: srv.Client(),
			})
			if err != nil {
				t.Fatal(err)
			}
			rel, err := prov.Check(context.Background(), updater.CheckRequest{
				CurrentVersion: "1.2.0",
				Platform:       "windows",
				Arch:           tc.arch,
			})
			if err != nil {
				t.Fatalf("endpoint.Check: %v", err)
			}
			if rel == nil {
				t.Fatal("expected release, got nil")
			}
			if rel.Artifact.Filename != tc.name {
				t.Fatalf("picked filename %q, want %q", rel.Artifact.Filename, tc.name)
			}
			if rel.Verification == nil || rel.Verification.DigestAlgo != "sha512" || rel.Verification.SignatureAlgo != "ed25519ph" {
				t.Fatalf("unexpected verification block: %+v", rel.Verification)
			}
			u := updater.New(noopHost{})
			if err := u.Init(updater.Config{
				CurrentVersion: "1.2.0",
				Providers:      []updater.Provider{prov},
				PublicKey:      []byte(pub),
				Platform:       "windows",
				Arch:           tc.arch,
			}); err != nil {
				t.Fatal(err)
			}
			checked, err := u.Check(context.Background())
			if err != nil || checked == nil {
				t.Fatalf("updater.Check: rel=%v err=%v", checked, err)
			}
			// Also confirm invalid filename with traversal is rejected by verifyManifest.
			bad := *m
			bad.Artifacts = []manifestObject{{
				URL:           "../evil.exe",
				Filename:      "../evil.exe",
				DigestAlgo:    "sha512",
				Digest:        m.Artifacts[0].Digest,
				SignatureAlgo: "ed25519ph",
				Signature:     m.Artifacts[0].Signature,
			}}
			if err := verifyManifest(&bad, dir, pub); err == nil || !strings.Contains(err.Error(), "invalid artifact filename") {
				t.Fatalf("expected invalid artifact filename error, got %v", err)
			}
		})
	}
}

func TestInferPlatformAndArch(t *testing.T) {
	cases := []struct {
		name     string
		wantPlat string
		wantArch string
	}{
		{"dev0-v1.3.0-windows-amd64.exe", "windows", "amd64"},
		{"dev0-v1.3.0-windows-arm64.exe", "windows", "arm64"},
		{"dev0-v3.3.0-darwin-arm64.tar.gz", "darwin", "arm64"},
		{"dev0-v3.3.0-darwin-amd64.tar.gz", "darwin", "amd64"},
		{"dev0-v3.3.0-linux-amd64.tar.gz", "linux", "amd64"},
		{"dev0-v3.3.0-linux-arm64.tar.gz", "linux", "arm64"},
		{"dev0-v1.3.0-windows-x64.exe", "windows", "amd64"},
		{"dev0-v1.3.0-windows-aarch64.exe", "windows", "arm64"},
		{"dev0.exe", "windows", ""},
	}
	for _, tc := range cases {
		if got := inferPlatform(tc.name); got != tc.wantPlat {
			t.Errorf("inferPlatform(%q) = %q, want %q", tc.name, got, tc.wantPlat)
		}
		if got := inferArch(tc.name); got != tc.wantArch {
			t.Errorf("inferArch(%q) = %q, want %q", tc.name, got, tc.wantArch)
		}
	}
}

func TestBuildAndVerifyMultiOSManifest(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	artifacts := []struct {
		name     string
		platform string
		arch     string
		filetype string
	}{
		{"dev0-v3.3.0-windows-amd64.exe", "windows", "amd64", "exe"},
		{"dev0-v3.3.0-windows-arm64.exe", "windows", "arm64", "exe"},
		{"dev0-v3.3.0-darwin-arm64.tar.gz", "darwin", "arm64", "tar.gz"},
		{"dev0-v3.3.0-darwin-amd64.tar.gz", "darwin", "amd64", "tar.gz"},
		{"dev0-v3.3.0-linux-amd64.tar.gz", "linux", "amd64", "tar.gz"},
		{"dev0-v3.3.0-linux-arm64.tar.gz", "linux", "arm64", "tar.gz"},
	}
	paths := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		p := filepath.Join(dir, a.name)
		if err := os.WriteFile(p, []byte("payload-"+a.name), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	m, err := buildManifest("3.3.0", "stable", "", "https://example.test/releases/v3.3.0", paths, priv)
	if err != nil {
		t.Fatalf("buildManifest: %v", err)
	}
	if len(m.Artifacts) != len(artifacts) {
		t.Fatalf("expected %d artifacts, got %d", len(artifacts), len(m.Artifacts))
	}
	for i, want := range artifacts {
		got := m.Artifacts[i]
		if got.Platform != want.platform || got.Arch != want.arch || got.Filetype != want.filetype {
			t.Errorf("artifact %s: got (%s,%s,%s), want (%s,%s,%s)", want.name, got.Platform, got.Arch, got.Filetype, want.platform, want.arch, want.filetype)
		}
	}
	if err := verifyManifest(m, dir, pub); err != nil {
		t.Fatalf("verifyManifest multi-OS: %v", err)
	}
}

func TestVerifyManifest_CoUpdateMetadata(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	appName := "dev0-v10.2.0-windows-amd64.exe"
	daemonName := "dev0d-v10.2.0-windows-amd64.exe"
	appBody := []byte("app-binary-bytes")
	daemonBody := []byte("daemon-binary-bytes")
	if err := os.WriteFile(filepath.Join(dir, appName), appBody, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, daemonName), daemonBody, 0o644); err != nil {
		t.Fatal(err)
	}
	prefix := "https://github.com/dev0hq/dev0/releases/download/v10.2.0"
	appManifest, err := buildManifest("10.2.0", "stable", "", prefix, []string{filepath.Join(dir, appName)}, priv)
	if err != nil {
		t.Fatal(err)
	}
	daemonManifest, err := buildManifest("10.2.0", "stable", "", prefix, []string{filepath.Join(dir, daemonName)}, priv)
	if err != nil {
		t.Fatal(err)
	}
	appSum := sha256.Sum256(appBody)
	daemonSum := sha256.Sum256(daemonBody)
	appEntry := appManifest.Artifacts[0]
	appEntry.SHA256 = hex.EncodeToString(appSum[:])
	daemonEntry := daemonManifest.Artifacts[0]
	daemonEntry.SHA256 = hex.EncodeToString(daemonSum[:])

	appManifest.Metadata = &manifestMetadata{
		CoUpdate: []coUpdatePair{{
			Platform: "windows",
			Arch:     "amd64",
			App:      appEntry,
			Daemon:   daemonEntry,
		}},
	}
	if err := verifyManifest(appManifest, dir, pub); err != nil {
		t.Fatalf("expected valid coUpdate manifest, got %v", err)
	}

	// Bad daemon SHA-256 fails.
	badSHA := *appManifest
	badSHAPair := appManifest.Metadata.CoUpdate[0]
	badSHAPair.Daemon.SHA256 = strings.Repeat("0", 64)
	badSHA.Metadata = &manifestMetadata{CoUpdate: []coUpdatePair{badSHAPair}}
	if err := verifyManifest(&badSHA, dir, pub); err == nil || !strings.Contains(err.Error(), "sha256 digest mismatch") {
		t.Fatalf("expected daemon sha256 mismatch, got %v", err)
	}

	// Missing daemon SHA-256 fails.
	missingSHA := *appManifest
	missingPair := appManifest.Metadata.CoUpdate[0]
	missingPair.Daemon.SHA256 = ""
	missingSHA.Metadata = &manifestMetadata{CoUpdate: []coUpdatePair{missingPair}}
	if err := verifyManifest(&missingSHA, dir, pub); err == nil || !strings.Contains(err.Error(), "missing valid 64-hex sha256") {
		t.Fatalf("expected missing sha256 error, got %v", err)
	}

	// Mismatched top-level app entry fails.
	mismatchApp := *appManifest
	mismatchPair := appManifest.Metadata.CoUpdate[0]
	mismatchPair.App.URL = prefix + "/other.exe"
	mismatchApp.Metadata = &manifestMetadata{CoUpdate: []coUpdatePair{mismatchPair}}
	if err := verifyManifest(&mismatchApp, dir, pub); err == nil || !strings.Contains(err.Error(), "does not match top-level artifact") {
		t.Fatalf("expected app mismatch error, got %v", err)
	}

	// Duplicate platform/arch pair fails.
	dup := *appManifest
	dup.Metadata = &manifestMetadata{CoUpdate: []coUpdatePair{appManifest.Metadata.CoUpdate[0], appManifest.Metadata.CoUpdate[0]}}
	if err := verifyManifest(&dup, dir, pub); err == nil || !strings.Contains(err.Error(), "duplicate coUpdate pair") {
		t.Fatalf("expected duplicate pair error, got %v", err)
	}

	// Wrong public key rejects daemon signature.
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyManifest(appManifest, dir, otherPub); err == nil {
		t.Fatal("expected verification failure with wrong public key")
	}
}
