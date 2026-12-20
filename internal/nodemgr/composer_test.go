package nodemgr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetectComposerManagedAndMissing(t *testing.T) {
	runtimesDir := t.TempDir()
	t.Setenv("PATH", t.TempDir())

	st := DetectComposer(runtimesDir)
	if st.Installed {
		t.Fatalf("expected not installed, got %+v", st)
	}

	compDir := ComposerDir(runtimesDir)
	if err := os.MkdirAll(compDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("<?php // fake composer phar")
	sum := sha256.Sum256(payload)
	wantHex := hex.EncodeToString(sum[:])

	phar := filepath.Join(compDir, "composer.phar")
	if err := os.WriteFile(phar, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	st = DetectComposer(runtimesDir)
	if !st.Installed || st.Source != "managed" || st.PharPath != phar || st.SHA256 != wantHex {
		t.Fatalf("unexpected managed ComposerStatus: %+v", st)
	}
}

func TestInstallComposerHTTPSAndSHA256Verification(t *testing.T) {
	payload := []byte("<?php __HALT_COMPILER(); ?>fake-phar-content")
	sum := sha256.Sum256(payload)
	validSHA := hex.EncodeToString(sum[:])
	wrongSHA := strings.Repeat("a", 64)

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/composer.phar":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(payload)
		case "/empty.phar":
			w.WriteHeader(http.StatusOK)
		case "/redirect-http":
			http.Redirect(w, r, "http://example.com/composer.phar", http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	runtimesDir := t.TempDir()
	ctx := context.Background()

	// Reject plain HTTP URL.
	if _, err := installComposerFromURL(ctx, srv.Client(), "http://127.0.0.1/composer.phar", runtimesDir, validSHA, true); err == nil {
		t.Fatal("expected HTTP URL rejection")
	}
	// Fail closed on missing checksum.
	if _, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/composer.phar", runtimesDir, "", true); err == nil {
		t.Fatal("expected empty checksum rejection")
	}
	// Fail closed on invalid checksum format.
	if _, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/composer.phar", runtimesDir, "not-a-sha", true); err == nil {
		t.Fatal("expected malformed checksum rejection")
	}
	// Fail closed on mismatched checksum and leave no phar behind.
	if _, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/composer.phar", runtimesDir, wrongSHA, true); err == nil {
		t.Fatal("expected checksum mismatch rejection")
	}
	if _, err := os.Stat(filepath.Join(ComposerDir(runtimesDir), "composer.phar")); !os.IsNotExist(err) {
		t.Fatal("expected no composer.phar written after checksum mismatch")
	}
	// Reject redirect downgrade to HTTP.
	if _, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/redirect-http", runtimesDir, validSHA, true); err == nil {
		t.Fatal("expected redirect downgrade rejection")
	}
	// Reject empty response body.
	if _, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/empty.phar", runtimesDir, validSHA, true); err == nil {
		t.Fatal("expected empty payload rejection")
	}

	// Happy path with uppercase SHA-256 input.
	st, err := installComposerFromURL(ctx, srv.Client(), srv.URL+"/composer.phar", runtimesDir, strings.ToUpper(validSHA), true)
	if err != nil {
		t.Fatalf("installComposerFromURL failed: %v", err)
	}
	if !st.Installed || !st.SHAVerified || st.Source != "managed" || st.SHA256 != validSHA {
		t.Fatalf("unexpected status: %+v", st)
	}
	got, err := os.ReadFile(st.PharPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatalf("installed phar content mismatch")
	}
}
