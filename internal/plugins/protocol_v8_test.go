package plugins

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type memRegistryPinStore struct {
	mu   sync.Mutex
	pins map[string]ed25519.PublicKey
}

func newMemRegistryPinStore() *memRegistryPinStore {
	return &memRegistryPinStore{pins: make(map[string]ed25519.PublicKey)}
}

func (m *memRegistryPinStore) LookupPin(id string) (ed25519.PublicKey, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pub, ok := m.pins[id]
	return pub, ok, nil
}

func (m *memRegistryPinStore) SavePin(id string, pub ed25519.PublicKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make(ed25519.PublicKey, len(pub))
	copy(cp, pub)
	m.pins[id] = cp
	return nil
}

func newV8MockSupervisor(t *testing.T, caps []string, replyProto int, handle func(enc *json.Encoder, req RPCRequest)) (*Supervisor, func()) {
	t.Helper()
	hostToPluginR, hostToPluginW := io.Pipe()
	pluginToHostR, pluginToHostW := io.Pipe()

	client := NewRPCClient(hostToPluginW, pluginToHostR, 5*time.Second, nil)
	sup := NewSupervisor(SupervisorConfig{
		Redact:     func(s string) string { return s },
		RPCTimeout: 5 * time.Second,
	})
	mp := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:              "p8",
				Name:            "Plugin v8",
				Version:         "1.0.0",
				ProtocolVersion: replyProto,
				Entry:           "p8.exe",
				SHA256:          strings.Repeat("a", 64),
				Capabilities:    caps,
			},
		},
		client:          client,
		state:           StateRunning,
		protocolVersion: replyProto,
		done:            make(chan struct{}),
	}
	client.SetHandlers(nil, func(method string, params json.RawMessage) {
		sup.handleInboundNotification(mp, method, params)
	})
	sup.plugins["p8"] = mp

	done := make(chan struct{})
	go func() {
		defer close(done)
		dec := json.NewDecoder(hostToPluginR)
		enc := json.NewEncoder(pluginToHostW)
		for {
			var frame struct {
				JSONRPC string          `json:"jsonrpc"`
				ID      *int64          `json:"id"`
				Method  string          `json:"method"`
				Params  json.RawMessage `json:"params"`
			}
			if err := dec.Decode(&frame); err != nil {
				return
			}
			if frame.ID == nil {
				continue
			}
			if handle != nil {
				handle(enc, RPCRequest{JSONRPC: frame.JSONRPC, ID: *frame.ID, Method: frame.Method, Params: frame.Params})
			}
		}
	}()

	cleanup := func() {
		_ = client.Close()
		_ = pluginToHostW.Close()
		<-done
	}
	return sup, cleanup
}

func TestProtocolV8NegotiationAndRetiresV5(t *testing.T) {
	if PluginProtocolVersion != 10 || MinPluginProtocolVersion != 8 {
		t.Fatalf("unexpected protocol constants: current=%d min=%d", PluginProtocolVersion, MinPluginProtocolVersion)
	}
	ctx := context.Background()

	// Manifest validation: v10/v9/v8/0 accepted; v7/v6/v5/v4/v3 rejected.
	base := PluginManifest{
		ID:              "v8-ok",
		Name:            "V8 Plugin",
		Version:         "1.0.0",
		ProtocolVersion: ProtocolVersionV8,
		Entry:           "bin/p8",
		SHA256:          strings.Repeat("a", 64),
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
	v7 := base
	v7.ProtocolVersion = ProtocolVersionV7
	if err := ValidateManifest(v7); !errors.Is(err, ErrPluginProtocolV7Retired) {
		t.Fatalf("expected ErrPluginProtocolV7Retired for v7 manifest, got %v", err)
	}
	v6 := base
	v6.ProtocolVersion = ProtocolVersionV6
	if err := ValidateManifest(v6); !errors.Is(err, ErrPluginProtocolV6Retired) {
		t.Fatalf("expected ErrPluginProtocolV6Retired for v6 manifest, got %v", err)
	}
	v5 := base
	v5.ProtocolVersion = ProtocolVersionV5
	if err := ValidateManifest(v5); !errors.Is(err, ErrPluginProtocolV5Retired) {
		t.Fatalf("expected ErrPluginProtocolV5Retired for v5 manifest, got %v", err)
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
				Result:  mustMarshalJSON(HelloResult{ProtocolVersion: want, Features: []string{"tofu-registry", "macos-sandbox"}}),
			})
		})
		got, feats, err := sup.NegotiateProtocolV8(ctx, "p8")
		cleanup()
		if err != nil || got != want || len(feats) != 2 {
			t.Fatalf("NegotiateProtocolV8 want=%d got=%d feats=%v err=%v", want, got, feats, err)
		}
	}

	// v5 retired.
	supV5, cleanupV5 := newV8MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV8, func(enc *json.Encoder, req RPCRequest) {
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      &req.ID,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV5}),
		})
	})
	if _, _, err := supV5.NegotiateProtocolV8(ctx, "p8"); !errors.Is(err, ErrPluginProtocolV5Retired) {
		cleanupV5()
		t.Fatalf("expected ErrPluginProtocolV5Retired, got %v", err)
	}
	cleanupV5()

	// Missing plugin.hello (-32601) returns ErrPluginProtocolV7Retired.
	supMissing, cleanupMissing := newV8MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV8, func(enc *json.Encoder, req RPCRequest) {
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      &req.ID,
			Error:   &RPCError{Code: rpcErrMethodNotFound, Message: "not found"},
		})
	})
	if _, _, err := supMissing.NegotiateProtocolV8(ctx, "p8"); !errors.Is(err, ErrPluginProtocolV7Retired) {
		cleanupMissing()
		t.Fatalf("expected ErrPluginProtocolV7Retired on -32601, got %v", err)
	}
	cleanupMissing()
}

func TestRegistryMandatoryEd25519AndTOFUPinning(t *testing.T) {
	pub1, priv1, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, priv2, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	unsigned := []byte(`{"schemaVersion":1,"name":"Unsigned","entries":[]}`)
	if err := VerifyRegistrySignature(unsigned, nil); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected missing key error for VerifyRegistrySignature(nil), got %v", err)
	}
	if err := VerifyRegistrySignature(unsigned, pub1); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected ErrRegistrySignatureMissing for unsigned index, got %v", err)
	}

	signed1, err := SignRegistryIndex(RegistryIndex{SchemaVersion: 1, Name: "Reg1", Entries: []RegistryEntry{}}, priv1)
	if err != nil {
		t.Fatal(err)
	}
	raw1, _ := json.Marshal(signed1)

	signed2, err := SignRegistryIndex(RegistryIndex{SchemaVersion: 1, Name: "Reg1", Entries: []RegistryEntry{}}, priv2)
	if err != nil {
		t.Fatal(err)
	}
	raw2, _ := json.Marshal(signed2)

	// Without pinned key, ParseRegistryIndexJSON fails closed even when self-signed.
	if _, err := ParseRegistryIndexJSON(raw1); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ParseRegistryIndexJSON to fail closed without OfficialRegistryPublicKey, got %v", err)
	}

	// TOFU pin store: first use pins valid signed index, second use accepts same key, rotation fails closed.
	pins := newMemRegistryPinStore()
	if _, err := VerifyOrPinRegistrySignature(unsigned, "https://reg.example.com/index.json", pins); !errors.Is(err, ErrRegistrySignatureMissing) {
		t.Fatalf("expected unsigned index rejected by TOFU, got %v", err)
	}
	pinnedPub, err := VerifyOrPinRegistrySignature(raw1, "https://reg.example.com/index.json", pins)
	if err != nil || !ed25519.PublicKey(pinnedPub).Equal(pub1) {
		t.Fatalf("TOFU first pin failed: pub=%x err=%v", pinnedPub, err)
	}
	if _, err := VerifyOrPinRegistrySignature(raw1, "https://reg.example.com/index.json", pins); err != nil {
		t.Fatalf("TOFU repeat verification failed: %v", err)
	}
	if _, err := VerifyOrPinRegistrySignature(raw2, "https://reg.example.com/index.json", pins); !errors.Is(err, ErrRegistryKeyMismatch) {
		t.Fatalf("expected ErrRegistryKeyMismatch on key rotation, got %v", err)
	}
}
