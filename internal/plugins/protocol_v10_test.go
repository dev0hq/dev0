package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestProtocolV10ManifestAndNegotiation(t *testing.T) {
	if PluginProtocolVersion != ProtocolVersionV10 || ProtocolVersionV10 != 10 || MinPluginProtocolVersion != ProtocolVersionV8 {
		t.Fatalf("unexpected plugin protocol constants: current=%d min=%d", PluginProtocolVersion, MinPluginProtocolVersion)
	}
	base := PluginManifest{
		ID:           "p10-test",
		Name:         "P10 Test",
		Version:      "1.0.0",
		Entry:        "plugin.exe",
		SHA256:       "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Capabilities: []string{CapReadSites},
	}
	for _, ver := range []int{0, ProtocolVersionV8, ProtocolVersionV9, ProtocolVersionV10} {
		m := base
		m.ProtocolVersion = ver
		if err := ValidateManifest(m); err != nil {
			t.Fatalf("expected protocolVersion %d valid, got %v", ver, err)
		}
	}
	if base.EffectiveProtocolVersion() != ProtocolVersionV8 {
		t.Fatalf("expected omitted protocolVersion to default to v8, got %d", base.EffectiveProtocolVersion())
	}
	v7 := base
	v7.ProtocolVersion = ProtocolVersionV7
	if err := ValidateManifest(v7); !errors.Is(err, ErrPluginProtocolV7Retired) {
		t.Fatalf("expected ErrPluginProtocolV7Retired for v7 manifest, got %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, want := range []int{ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8} {
		sup, cleanup := newV8MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV10, func(enc *json.Encoder, req RPCRequest) {
			id := req.ID
			res, _ := json.Marshal(HelloResult{ProtocolVersion: want, Features: []string{"session-token"}})
			_ = enc.Encode(RPCResponse{JSONRPC: JSONRPCVersion, ID: &id, Result: res})
		})
		got, _, err := sup.NegotiateProtocolV10(ctx, "p8")
		cleanup()
		if err != nil || got != want {
			t.Fatalf("NegotiateProtocolV10 want=%d got=%d err=%v", want, got, err)
		}
	}

	// Retired v7 rejected cleanly with ErrPluginProtocolV7Retired.
	supV7, cleanupV7 := newV8MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV10, func(enc *json.Encoder, req RPCRequest) {
		id := req.ID
		res, _ := json.Marshal(HelloResult{ProtocolVersion: ProtocolVersionV7})
		_ = enc.Encode(RPCResponse{JSONRPC: JSONRPCVersion, ID: &id, Result: res})
	})
	defer cleanupV7()
	if _, _, err := supV7.NegotiateProtocolV10(ctx, "p8"); !errors.Is(err, ErrPluginProtocolV7Retired) {
		t.Fatalf("expected ErrPluginProtocolV7Retired, got %v", err)
	}
}
