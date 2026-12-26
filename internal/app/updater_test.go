package app

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
)

func TestDecodeUpdaterPublicKey(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pkixDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pkixPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pkixDER})

	// Empty key returns nil, nil (unsigned checksum-only mode).
	got, err := decodeUpdaterPublicKey("   ")
	if err != nil || got != nil {
		t.Fatalf("empty key: got=(%v,%v), want=(nil,nil)", got, err)
	}

	// Valid raw 32-byte Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("raw32 key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Valid PKIX DER Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pkixDER))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("pkix DER key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Valid PKIX PEM Ed25519 key (base64).
	got, err = decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(pkixPEM))
	if err != nil || !bytes.Equal(got, pub) {
		t.Fatalf("pkix PEM key: err=%v match=%v", err, bytes.Equal(got, pub))
	}

	// Reject invalid base64.
	if _, err := decodeUpdaterPublicKey("not-valid-base64!!!"); err == nil {
		t.Fatal("expected error for invalid base64, got nil")
	}

	// Reject wrong key lengths (fail closed).
	for _, length := range []int{1, 16, 31, 33, 64} {
		bad := base64.StdEncoding.EncodeToString(make([]byte, length))
		if _, err := decodeUpdaterPublicKey(bad); err == nil {
			t.Fatalf("expected error for %d-byte key, got nil", length)
		}
	}

	// Reject non-Ed25519 PKIX public key (ECDSA P-256).
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeUpdaterPublicKey(base64.StdEncoding.EncodeToString(ecDER)); err == nil {
		t.Fatal("expected error for ECDSA PKIX key, got nil")
	}
}

func TestBuildUpdaterConfig(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	// Empty key uses unsigned GitHub provider.
	cfg, err := buildUpdaterConfig("v1.2.0", true, "")
	if err != nil {
		t.Fatalf("empty key config: %v", err)
	}
	if cfg.CurrentVersion != "1.2.0" {
		t.Fatalf("CurrentVersion = %q, want %q", cfg.CurrentVersion, "1.2.0")
	}
	if len(cfg.PublicKey) != 0 {
		t.Fatalf("expected empty PublicKey, got %d bytes", len(cfg.PublicKey))
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Name() != "github" {
		t.Fatalf("expected github provider for unsigned build, got %v", cfg.Providers)
	}
	if cfg.CheckInterval != updaterCheckInterval {
		t.Fatalf("expected CheckInterval=%v, got %v", updaterCheckInterval, cfg.CheckInterval)
	}

	// Valid key uses Wails endpoint provider with pinned Ed25519 key (no unsigned fallback).
	cfg, err = buildUpdaterConfig("1.3.0", false, base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatalf("signed key config: %v", err)
	}
	if !bytes.Equal(cfg.PublicKey, pub) {
		t.Fatalf("PublicKey mismatch")
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Name() != "endpoint" {
		t.Fatalf("expected single endpoint provider for signed build, got %v", cfg.Providers)
	}
	if cfg.CheckInterval != 0 {
		t.Fatalf("expected zero CheckInterval when autoCheck=false, got %v", cfg.CheckInterval)
	}

	// Invalid key fails closed (must not fall back to unsigned github provider).
	if _, err := buildUpdaterConfig("1.3.0", false, "%%%bad%%%"); err == nil {
		t.Fatal("expected error for invalid base64 key, got nil")
	}
	shortKey := base64.StdEncoding.EncodeToString(make([]byte, 24))
	if _, err := buildUpdaterConfig("1.3.0", false, shortKey); err == nil {
		t.Fatal("expected error for wrong-length key, got nil")
	}
}

func TestGetUpdateStatusSigned(t *testing.T) {
	orig := UpdaterPublicKeyBase64
	t.Cleanup(func() { UpdaterPublicKeyBase64 = orig })

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{}

	UpdaterPublicKeyBase64 = ""
	if st := a.GetUpdateStatus(); st.Signed || st.Error != "" {
		t.Fatalf("empty key: expected Signed=false Error=\"\", got %+v", st)
	}

	UpdaterPublicKeyBase64 = base64.StdEncoding.EncodeToString(pub)
	if st := a.GetUpdateStatus(); !st.Signed || st.Error != "" {
		t.Fatalf("valid key: expected Signed=true Error=\"\", got %+v", st)
	}

	UpdaterPublicKeyBase64 = base64.StdEncoding.EncodeToString(make([]byte, 12))
	if st := a.GetUpdateStatus(); st.Signed || st.Error == "" || !st.SignatureFailed || st.RecoveryHint == "" {
		t.Fatalf("invalid key: expected Signed=false, SignatureFailed=true, non-empty Error & RecoveryHint, got %+v", st)
	}
}

func TestUpdateChannelAndSignatureRecovery(t *testing.T) {
	a := &App{}
	shell := &ShellAPI{a: a}

	if _, err := shell.SetUpdateChannel("nightly"); err == nil {
		t.Fatal("expected unsupported update channel rejected")
	}

	st, err := shell.SetUpdateChannel(UpdateChannelPrerelease)
	if err != nil || st.Channel != UpdateChannelPrerelease {
		t.Fatalf("expected prerelease channel set, got st=%+v err=%v", st, err)
	}

	cfg, err := buildUpdaterConfigWithChannel("1.0.0", false, "", UpdateChannelPrerelease)
	if err != nil || cfg.Channel != UpdateChannelPrerelease {
		t.Fatalf("expected prerelease config, got cfg=%+v err=%v", cfg, err)
	}

	sigFailed, hint := classifyUpdateError("verify: Ed25519 signature mismatch")
	if !sigFailed || !strings.Contains(strings.ToLower(hint), "do not install") {
		t.Fatalf("expected actionable signature recovery hint, got sigFailed=%v hint=%q", sigFailed, hint)
	}
	nonSig, _ := classifyUpdateError("network timeout reaching api.github.com")
	if nonSig {
		t.Fatal("network timeout should not be classified as signature failure")
	}

	prog := normalizeUpdateProgressEvent(map[string]any{"written": 50, "total": 200, "rate": 1024})
	if pct, _ := prog["percent"].(float64); pct != 25 {
		t.Fatalf("expected 25%% progress, got %+v", prog)
	}
}
