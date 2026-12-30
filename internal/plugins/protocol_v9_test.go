package plugins

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"testing"
	"time"
)

func TestProtocolV9NegotiationAndRetiresV6(t *testing.T) {
	if PluginProtocolVersion != 10 || MinPluginProtocolVersion != 8 {
		t.Fatalf("unexpected protocol constants: current=%d min=%d", PluginProtocolVersion, MinPluginProtocolVersion)
	}
	ctx := context.Background()

	// Manifest validation: 0, 8, 9, 10 accepted; 7, 6, 5, 4, 3 rejected.
	base := PluginManifest{
		ID:              "v9-plugin",
		Name:            "V9 Zero-Trust Plugin",
		Version:         "1.0.0",
		ProtocolVersion: ProtocolVersionV9,
		Entry:           "bin/p9",
		SHA256:          "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Capabilities:    []string{CapReadSites},
	}
	for _, ver := range []int{0, ProtocolVersionV8, ProtocolVersionV9, ProtocolVersionV10} {
		m := base
		m.ProtocolVersion = ver
		if err := ValidateManifest(m); err != nil {
			t.Fatalf("ValidateManifest v%d: %v", ver, err)
		}
	}
	omitted := base
	omitted.ProtocolVersion = 0
	if omitted.EffectiveProtocolVersion() != ProtocolVersionV8 {
		t.Fatalf("expected omitted protocolVersion to default to 8, got %d", omitted.EffectiveProtocolVersion())
	}
	v6 := base
	v6.ProtocolVersion = ProtocolVersionV6
	if err := ValidateManifest(v6); !errors.Is(err, ErrPluginProtocolV6Retired) {
		t.Fatalf("expected ErrPluginProtocolV6Retired for v6 manifest, got %v", err)
	}

	// Negotiate v10, v9, v8 cleanly.
	for _, want := range []int{ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8} {
		sup, cleanup := newV8MockSupervisor(t, []string{CapReadSites}, want, func(enc *json.Encoder, req RPCRequest) {
			var params HelloParams
			if err := json.Unmarshal(req.Params, &params); err != nil {
				t.Errorf("decode hello params: %v", err)
			}
			if params.ProtocolVersion != 10 || params.MinProtocolVersion != 8 {
				t.Errorf("unexpected hello params: %+v", params)
			}
			_ = enc.Encode(RPCResponse{
				JSONRPC: JSONRPCVersion,
				ID:      &req.ID,
				Result:  mustMarshalJSON(HelloResult{ProtocolVersion: want, Features: []string{"session-tokens", "cosign"}}),
			})
		})
		got, feats, err := sup.NegotiateProtocolV9(ctx, "p8")
		cleanup()
		if err != nil || got != want || len(feats) != 2 {
			t.Fatalf("NegotiateProtocolV9 want=%d got=%d feats=%v err=%v", want, got, feats, err)
		}
	}

	// Reject retired v6.
	supV6, cleanupV6 := newV8MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV8, func(enc *json.Encoder, req RPCRequest) {
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      &req.ID,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV6}),
		})
	})
	if _, _, err := supV6.NegotiateProtocolV9(ctx, "p8"); !errors.Is(err, ErrPluginProtocolV6Retired) {
		cleanupV6()
		t.Fatalf("expected ErrPluginProtocolV6Retired, got %v", err)
	}
	cleanupV6()
}

func TestSessionTokenLifecycleAndScoping(t *testing.T) {
	mgr, err := NewSessionTokenManager(2*time.Minute, 5*time.Minute)
	if err != nil {
		t.Fatalf("NewSessionTokenManager: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	mgr.nowFn = func() time.Time { return now }

	// Issue rejects disallowed capability.
	if _, _, err := mgr.Issue("alpha", []string{"admin:root"}, time.Minute); err == nil {
		t.Fatal("expected disallowed capability to be rejected")
	}

	// Issue clamps TTL to maxTTL.
	tok, claims, err := mgr.Issue("alpha", []string{CapReadSites, CapReadLogs, CapReadSites}, time.Hour)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	if len(claims.Capabilities) != 2 {
		t.Fatalf("expected deduplicated capabilities, got %v", claims.Capabilities)
	}
	if claims.ExpiresAt-claims.IssuedAt != int64((5 * time.Minute).Seconds()) {
		t.Fatalf("expected TTL clamped to 5m, got %ds", claims.ExpiresAt-claims.IssuedAt)
	}

	// Verify succeeds for matching plugin and granted cap.
	if _, err := mgr.Verify(tok, "alpha", CapReadSites); err != nil {
		t.Fatalf("Verify valid: %v", err)
	}
	// Wrong plugin rejected.
	if _, err := mgr.Verify(tok, "beta", CapReadSites); !errors.Is(err, ErrSessionTokenPluginMismatch) {
		t.Fatalf("expected ErrSessionTokenPluginMismatch, got %v", err)
	}
	// Un-granted capability rejected.
	if _, err := mgr.Verify(tok, "alpha", CapDBDriver); !errors.Is(err, ErrSessionTokenCapabilityDenied) {
		t.Fatalf("expected ErrSessionTokenCapabilityDenied, got %v", err)
	}
	// Tampered signature rejected.
	if _, err := mgr.Verify(tok+"x", "alpha", CapReadSites); !errors.Is(err, ErrSessionTokenInvalid) {
		t.Fatalf("expected ErrSessionTokenInvalid on tampered token, got %v", err)
	}

	// RevokePlugin invalidates token immediately.
	mgr.RevokePlugin("alpha")
	if _, err := mgr.Verify(tok, "alpha", CapReadSites); !errors.Is(err, ErrSessionTokenRevoked) {
		t.Fatalf("expected ErrSessionTokenRevoked, got %v", err)
	}

	// Expired token rejected.
	tok2, _, err := mgr.Issue("alpha", []string{CapReadSites}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if _, err := mgr.Verify(tok2, "alpha", CapReadSites); !errors.Is(err, ErrSessionTokenExpired) {
		t.Fatalf("expected ErrSessionTokenExpired, got %v", err)
	}
}

func TestCosignAndMandatoryFeedVerification(t *testing.T) {
	// Generate ECDSA P-256 keypair (Cosign standard).
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: ecDER})

	otherECPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherECDER, _ := x509.MarshalPKIXPublicKey(&otherECPriv.PublicKey)
	otherECPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: otherECDER})

	payload := []byte(`{"schemaVersion":2,"name":"feed","entries":[]}`)
	digest := sha256.Sum256(payload)
	sig, err := ecdsa.SignASN1(rand.Reader, ecPriv, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	bundleJSON, _ := json.Marshal(CosignBundle{
		MediaType: "application/vnd.dev.sigstore.bundle+json;version=0.1",
		Payload:   base64.StdEncoding.EncodeToString(payload),
		Signature: base64.StdEncoding.EncodeToString(sig),
		PublicKey: string(ecPEM),
	})

	if err := VerifyCosignBundle(payload, bundleJSON, ecPEM); err != nil {
		t.Fatalf("VerifyCosignBundle valid ECDSA failed: %v", err)
	}
	if err := VerifyCosignBundle(payload, bundleJSON, otherECPEM); !errors.Is(err, ErrCosignKeyMismatch) {
		t.Fatalf("expected ErrCosignKeyMismatch, got %v", err)
	}
	if err := VerifyCosignBundle([]byte(`{"tampered":true}`), bundleJSON, ecPEM); !errors.Is(err, ErrCosignBundleInvalid) {
		t.Fatalf("expected ErrCosignBundleInvalid on tampered payload, got %v", err)
	}

	// Mandatory feed verification accepts Cosign or Ed25519, rejects unsigned.
	if err := VerifyRegistryFeedMandatory(payload, FeedSignatureModeCosign, nil, bundleJSON, ecPEM); err != nil {
		t.Fatalf("VerifyRegistryFeedMandatory cosign failed: %v", err)
	}
	if err := VerifyRegistryFeedMandatory(payload, FeedSignatureModeAnySigned, nil, nil, nil); !errors.Is(err, ErrFeedUnsigned) {
		t.Fatalf("expected ErrFeedUnsigned when no signatures/keys provided, got %v", err)
	}

	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	idx, err := SignRegistryIndex(RegistryIndex{Name: "ed-feed", Entries: []RegistryEntry{}}, edPriv)
	if err != nil {
		t.Fatal(err)
	}
	edRaw, _ := json.Marshal(idx)
	if err := VerifyRegistryFeedMandatory(edRaw, FeedSignatureModeAnySigned, edPub, nil, nil); err != nil {
		t.Fatalf("VerifyRegistryFeedMandatory ed25519 failed: %v", err)
	}
	if err := VerifyRegistryFeedMandatory(payload, FeedSignatureModeEd25519, edPub, nil, nil); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected ErrRegistrySignatureMissing on unsigned ed25519 feed, got %v", err)
	}
}

func TestSandboxLimitsHelper(t *testing.T) {
	sb, err := NewSandbox(SandboxLimits{
		MemoryLimitBytes: 128 << 20,
		MaxProcesses:     4,
		CPULimitPercent:  50,
		CPUTimeLimitSec:  30,
	})
	if err != nil {
		t.Fatalf("NewSandbox with CPU/memory caps: %v", err)
	}
	defer func() { _ = sb.Close() }()
	got := sb.Limits()
	if got.MemoryLimitBytes != 128<<20 || got.MaxProcesses != 4 || got.CPULimitPercent != 50 || got.CPUTimeLimitSec != 30 {
		t.Fatalf("unexpected sandbox limits: %+v", got)
	}
	if err := ApplySelfNoNewPrivs(); err != nil {
		t.Fatalf("ApplySelfNoNewPrivs unexpected error: %v", err)
	}
}
