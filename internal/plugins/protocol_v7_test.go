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

func newV7MockSupervisor(
	t *testing.T,
	caps []string,
	protoVer int,
	handle func(enc *json.Encoder, req RPCRequest),
	handleNotif ...func(notif RPCNotification),
) (*Supervisor, func()) {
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
				ID:              "p7",
				Name:            "Plugin v7",
				Version:         "1.0.0",
				ProtocolVersion: protoVer,
				Entry:           "p7.exe",
				SHA256:          strings.Repeat("a", 64),
				Capabilities:    caps,
			},
		},
		client:          client,
		state:           StateRunning,
		protocolVersion: protoVer,
		done:            make(chan struct{}),
	}
	client.SetHandlers(nil, func(method string, params json.RawMessage) {
		sup.handleInboundNotification(mp, method, params)
	})
	sup.plugins["p7"] = mp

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
				if len(handleNotif) > 0 && handleNotif[0] != nil {
					handleNotif[0](RPCNotification{JSONRPC: frame.JSONRPC, Method: frame.Method, Params: frame.Params})
				}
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

func TestProtocolV7NegotiationAndRetiresV4(t *testing.T) {
	if PluginProtocolVersion != 10 || MinPluginProtocolVersion != 8 {
		t.Fatalf("unexpected protocol constants: current=%d min=%d", PluginProtocolVersion, MinPluginProtocolVersion)
	}
	ctx := context.Background()

	for _, want := range []int{ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8} {
		sup, cleanup := newV7MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV8, func(enc *json.Encoder, req RPCRequest) {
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
				Result:  mustMarshalJSON(HelloResult{ProtocolVersion: want, Features: []string{"stream-cancel", "credits"}}),
			})
		})
		got, feats, err := sup.NegotiateProtocolV7(ctx, "p7")
		cleanup()
		if err != nil || got != want || len(feats) != 2 {
			t.Fatalf("NegotiateProtocolV7 want=%d got=%d feats=%v err=%v", want, got, feats, err)
		}
	}

	// v4 retired.
	supV4, cleanupV4 := newV7MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV5, func(enc *json.Encoder, req RPCRequest) {
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      &req.ID,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV4}),
		})
	})
	if _, _, err := supV4.NegotiateProtocolV7(ctx, "p7"); !errors.Is(err, ErrPluginProtocolV4Retired) {
		cleanupV4()
		t.Fatalf("expected ErrPluginProtocolV4Retired, got %v", err)
	}
	cleanupV4()

	// v3 rejected.
	supV3, cleanupV3 := newV7MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV5, func(enc *json.Encoder, req RPCRequest) {
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      &req.ID,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV3}),
		})
	})
	if _, _, err := supV3.NegotiateProtocolV7(ctx, "p7"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV3()
		t.Fatalf("expected ErrPluginProtocolV3Retired, got %v", err)
	}
	cleanupV3()
}

func TestProtocolV7StreamCreditsAndCancelOnAbort(t *testing.T) {
	var (
		mu         sync.Mutex
		gotCredits int
		gotCancel  bool
		cancelMsg  string
	)
	sup, cleanup := newV7MockSupervisor(
		t,
		[]string{CapDBDriverStream},
		ProtocolVersionV7,
		func(enc *json.Encoder, req RPCRequest) {
			if req.Method != MethodDBQueryStream {
				return
			}
			var sreq DBQueryStreamRequest
			_ = json.Unmarshal(req.Params, &sreq)
			_ = enc.Encode(RPCResponse{
				JSONRPC: JSONRPCVersion,
				ID:      &req.ID,
				Result:  mustMarshalJSON(map[string]any{"streamId": sreq.StreamID}),
			})
			for i := 0; i < 6; i++ {
				_ = enc.Encode(RPCNotification{
					JSONRPC: JSONRPCVersion,
					Method:  MethodDBQueryStreamChunk,
					Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: sreq.StreamID, Columns: []string{"id"}, Rows: [][]any{{i}}, Seq: i}),
				})
			}
			_ = enc.Encode(RPCNotification{
				JSONRPC: JSONRPCVersion,
				Method:  MethodDBQueryStreamEnd,
				Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: sreq.StreamID, TotalRows: 6}),
			})
		},
		func(notif RPCNotification) {
			mu.Lock()
			defer mu.Unlock()
			switch notif.Method {
			case MethodDBQueryStreamCredit:
				var p DBQueryStreamCreditParams
				if json.Unmarshal(notif.Params, &p) == nil {
					gotCredits += p.Credits
				}
			case MethodDBQueryStreamCancel:
				var p DBQueryStreamCancelParams
				if json.Unmarshal(notif.Params, &p) == nil {
					gotCancel = true
					cancelMsg = p.Reason
				}
			}
		},
	)
	defer cleanup()

	abortErr := errors.New("stop now")
	rows := 0
	_, err := sup.StreamDBQueryViaPluginV7(context.Background(), "p7", DBQueryStreamRequest{SQL: "SELECT 1"}, func(ch DBQueryStreamChunk) error {
		rows += len(ch.Rows)
		if rows >= 5 {
			return abortErr
		}
		return nil
	})
	if !errors.Is(err, abortErr) {
		t.Fatalf("expected abortErr, got %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if gotCredits < defaultDBStreamCredits {
		t.Fatalf("expected initial credits >= %d, got %d", defaultDBStreamCredits, gotCredits)
	}
	if !gotCancel || cancelMsg != "consumer aborted" {
		t.Fatalf("expected cancel notification (consumer aborted), got cancel=%v msg=%q", gotCancel, cancelMsg)
	}
}

func TestRegistryRequiresEd25519SignatureByDefault(t *testing.T) {
	unsigned := []byte(`{"schemaVersion":1,"name":"Unsigned","entries":[]}`)
	if err := VerifyRegistrySignature(unsigned, nil); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected unpinned VerifyRegistrySignature rejected, got %v", err)
	}
	if _, err := ParseRegistryIndexJSON(unsigned); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected ParseRegistryIndexJSON to reject unpinned unsigned index, got %v", err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := SignRegistryIndex(RegistryIndex{
		SchemaVersion: 1,
		Name:          "Signed",
		Entries:       []RegistryEntry{},
	}, priv)
	if err != nil {
		t.Fatal(err)
	}
	rawSigned, err := json.Marshal(signed)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyRegistrySignature(rawSigned, pub); err != nil {
		t.Fatalf("VerifyRegistrySignature valid signed failed: %v", err)
	}
	if _, err := ParseRegistryIndexJSONPinned(rawSigned, pub); err != nil {
		t.Fatalf("ParseRegistryIndexJSONPinned valid signed failed: %v", err)
	}
	if _, err := ParseRegistryIndexJSON(rawSigned); !errors.Is(err, ErrRegistrySignatureInvalid) {
		t.Fatalf("expected unpinned ParseRegistryIndexJSON to reject self-signed index, got %v", err)
	}
}

func TestProtocolV7CreditsSentAfterStreamOpen(t *testing.T) {
	var (
		mu         sync.Mutex
		openedID   string
		events     []string
		gotCredits int
		outEnc     *json.Encoder
	)
	sup, cleanup := newV7MockSupervisor(
		t,
		[]string{CapDBDriverStream},
		ProtocolVersionV7,
		func(enc *json.Encoder, req RPCRequest) {
			if req.Method != MethodDBQueryStream {
				return
			}
			var sreq DBQueryStreamRequest
			_ = json.Unmarshal(req.Params, &sreq)
			mu.Lock()
			openedID = sreq.StreamID
			outEnc = enc
			events = append(events, "open:"+sreq.StreamID)
			mu.Unlock()
			_ = enc.Encode(RPCResponse{
				JSONRPC: JSONRPCVersion,
				ID:      &req.ID,
				Result:  mustMarshalJSON(map[string]any{"streamId": sreq.StreamID, "accepted": true}),
			})
		},
		func(notif RPCNotification) {
			if notif.Method != MethodDBQueryStreamCredit {
				return
			}
			var p DBQueryStreamCreditParams
			if json.Unmarshal(notif.Params, &p) != nil {
				return
			}
			mu.Lock()
			events = append(events, "credit:"+p.StreamID)
			// Strict credit-gated plugin: ignore credits for unknown streams.
			if p.StreamID != openedID || outEnc == nil {
				mu.Unlock()
				return
			}
			gotCredits += p.Credits
			enc := outEnc
			sid := openedID
			mu.Unlock()

			_ = enc.Encode(RPCNotification{
				JSONRPC: JSONRPCVersion,
				Method:  MethodDBQueryStreamChunk,
				Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: sid, Columns: []string{"id"}, Rows: [][]any{{1}, {2}}, Seq: 1}),
			})
			_ = enc.Encode(RPCNotification{
				JSONRPC: JSONRPCVersion,
				Method:  MethodDBQueryStreamEnd,
				Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: sid, TotalRows: 2}),
			})
		},
	)
	defer cleanup()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	total, err := sup.StreamDBQueryViaPluginV7(ctx, "p7", DBQueryStreamRequest{StreamID: "ord-1", SQL: "SELECT id FROM t"}, nil)
	if err != nil {
		t.Fatalf("expected credit-gated plugin stream to succeed, got %v", err)
	}
	if total != 2 {
		t.Fatalf("expected 2 rows, got %d", total)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 || events[0] != "open:ord-1" || events[1] != "credit:ord-1" {
		t.Fatalf("expected open before credit, got sequence: %v", events)
	}
	if gotCredits != defaultDBStreamCredits {
		t.Fatalf("expected %d credits delivered to open stream, got %d", defaultDBStreamCredits, gotCredits)
	}
}

func TestProtocolV7StreamReturnsPromptlyOnEOF(t *testing.T) {
	// 1. Mid-stream EOF without db.query.stream.end returns error promptly instead of hanging 2 minutes.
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
				ID:              "p7",
				Name:            "Plugin v7",
				Version:         "1.0.0",
				ProtocolVersion: ProtocolVersionV7,
				Entry:           "p7.exe",
				SHA256:          strings.Repeat("a", 64),
				Capabilities:    []string{CapDBDriverStream},
			},
		},
		client:          client,
		state:           StateRunning,
		protocolVersion: ProtocolVersionV7,
		done:            make(chan struct{}),
	}
	client.SetHandlers(nil, func(method string, params json.RawMessage) {
		sup.handleInboundNotification(mp, method, params)
	})
	sup.plugins["p7"] = mp

	go func() {
		dec := json.NewDecoder(hostToPluginR)
		enc := json.NewEncoder(pluginToHostW)
		var req struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := dec.Decode(&req); err != nil || req.ID == nil {
			_ = pluginToHostW.Close()
			return
		}
		var sreq DBQueryStreamRequest
		_ = json.Unmarshal(req.Params, &sreq)
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Result:  mustMarshalJSON(map[string]any{"streamId": sreq.StreamID, "accepted": true}),
		})
		_ = enc.Encode(RPCNotification{
			JSONRPC: JSONRPCVersion,
			Method:  MethodDBQueryStreamChunk,
			Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: sreq.StreamID, Columns: []string{"id"}, Rows: [][]any{{42}}, Seq: 1}),
		})
		// Close stdout WITHOUT sending db.query.stream.end.
		_ = pluginToHostW.Close()
		_ = hostToPluginR.Close()
	}()

	start := time.Now()
	// Use background context (which would default to 2-minute maxDBStreamDuration) to prove EOF wakes immediately.
	rows, err := sup.StreamDBQueryViaPluginV7(context.Background(), "p7", DBQueryStreamRequest{SQL: "SELECT 42"}, nil)
	elapsed := time.Since(start)
	_ = client.Close()
	if err == nil {
		t.Fatal("expected error on EOF without db.query.stream.end")
	}
	if !strings.Contains(err.Error(), "ended unexpectedly") {
		t.Fatalf("expected EOF error message, got %v", err)
	}
	if rows != 1 {
		t.Fatalf("expected 1 buffered row drained before EOF error, got %d", rows)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected prompt return on EOF, took %v", elapsed)
	}
}

func TestProtocolV7StreamDrainsBufferedEndOnEOF(t *testing.T) {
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
				ID:              "p7",
				Name:            "Plugin v7",
				Version:         "1.0.0",
				ProtocolVersion: ProtocolVersionV7,
				Entry:           "p7.exe",
				SHA256:          strings.Repeat("a", 64),
				Capabilities:    []string{CapDBDriverStream},
			},
		},
		client:          client,
		state:           StateRunning,
		protocolVersion: ProtocolVersionV7,
		done:            make(chan struct{}),
	}
	client.SetHandlers(nil, func(method string, params json.RawMessage) {
		sup.handleInboundNotification(mp, method, params)
	})
	sup.plugins["p7"] = mp

	go func() {
		dec := json.NewDecoder(hostToPluginR)
		enc := json.NewEncoder(pluginToHostW)
		var req struct {
			ID     *int64          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := dec.Decode(&req); err != nil || req.ID == nil {
			_ = pluginToHostW.Close()
			return
		}
		var sreq DBQueryStreamRequest
		_ = json.Unmarshal(req.Params, &sreq)
		_ = enc.Encode(RPCResponse{
			JSONRPC: JSONRPCVersion,
			ID:      req.ID,
			Result:  mustMarshalJSON(map[string]any{"streamId": sreq.StreamID, "accepted": true}),
		})
		_ = enc.Encode(RPCNotification{
			JSONRPC: JSONRPCVersion,
			Method:  MethodDBQueryStreamChunk,
			Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: sreq.StreamID, Columns: []string{"id"}, Rows: [][]any{{1}, {2}}, Seq: 1}),
		})
		_ = enc.Encode(RPCNotification{
			JSONRPC: JSONRPCVersion,
			Method:  MethodDBQueryStreamEnd,
			Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: sreq.StreamID, TotalRows: 2}),
		})
		_ = pluginToHostW.Close()
		_ = hostToPluginR.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := sup.StreamDBQueryViaPluginV7(ctx, "p7", DBQueryStreamRequest{SQL: "SELECT id FROM t"}, nil)
	_ = client.Close()
	if err != nil || rows != 2 {
		t.Fatalf("expected buffered end to succeed with 2 rows, got rows=%d err=%v", rows, err)
	}
}
