package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func mustMarshalJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func newV6MockSupervisor(t *testing.T, caps []string, replyProto int, handler func(enc *json.Encoder, req RPCRequest)) (*Supervisor, func()) {
	t.Helper()
	cInR, cInW := io.Pipe()
	cOutR, cOutW := io.Pipe()
	client := NewRPCClient(cInW, cOutR, 5*time.Second, func(s string) string {
		return strings.ReplaceAll(s, "SECRET_TOKEN", "[REDACTED]")
	})
	sup := NewSupervisor(SupervisorConfig{
		Redact: func(s string) string { return strings.ReplaceAll(s, "SECRET_TOKEN", "[REDACTED]") },
	})
	mp := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:              "p6",
				Name:            "Mock V6",
				Version:         "1.0.0",
				ProtocolVersion: replyProto,
				Capabilities:    caps,
			},
		},
		client:          client,
		stderr:          newRedactingWriter("p6", defaultMaxStderrBytes, func(s string) string { return s }, nil),
		state:           StateRunning,
		protocolVersion: replyProto,
	}
	client.SetHandlers(
		func(callCtx context.Context, req RPCRequest) (any, *RPCError) {
			return sup.handleInboundRequest(callCtx, mp, req)
		},
		func(method string, params json.RawMessage) {
			sup.handleInboundNotification(mp, method, params)
		},
	)
	sup.plugins["p6"] = mp
	go func() {
		dec := json.NewDecoder(cInR)
		enc := json.NewEncoder(cOutW)
		var frame struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      *int64          `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		for {
			if err := dec.Decode(&frame); err != nil {
				return
			}
			if frame.ID == nil {
				continue
			}
			handler(enc, RPCRequest{JSONRPC: frame.JSONRPC, ID: *frame.ID, Method: frame.Method, Params: frame.Params})
		}
	}()
	return sup, func() {
		_ = client.Close()
		_ = cInR.Close()
		_ = cOutW.Close()
	}
}

func TestPluginProtocolV6NegotiationAndRetirement(t *testing.T) {
	if PluginProtocolVersion != 10 || MinPluginProtocolVersion != 8 {
		t.Fatalf("unexpected protocol constants: current=%d min=%d", PluginProtocolVersion, MinPluginProtocolVersion)
	}
	ctx := context.Background()

	// v10 manifest accepted and EffectiveProtocolVersion == 10; omitted defaults to 8.
	m := PluginManifest{
		ID:              "v6-ok",
		Name:            "V6 Stream",
		Version:         "1.0.0",
		ProtocolVersion: PluginProtocolVersion,
		Entry:           "bin/p6",
		SHA256:          strings.Repeat("a", 64),
		Capabilities:    []string{CapDBDriverStream},
	}
	if err := ValidateManifest(m); err != nil {
		t.Fatalf("ValidateManifest v10: %v", err)
	}
	if m.EffectiveProtocolVersion() != 10 {
		t.Fatalf("expected EffectiveProtocolVersion 10, got %d", m.EffectiveProtocolVersion())
	}
	omitted := m
	omitted.ProtocolVersion = 0
	if omitted.EffectiveProtocolVersion() != 8 {
		t.Fatalf("expected omitted protocolVersion to default to 8, got %d", omitted.EffectiveProtocolVersion())
	}

	// Negotiate v10, v9, v8 cleanly.
	for _, want := range []int{ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8} {
		sup, cleanup := newV6MockSupervisor(t, []string{CapDBDriverStream}, want, func(enc *json.Encoder, req RPCRequest) {
			id := req.ID
			_ = enc.Encode(RPCResponse{
				JSONRPC: "2.0",
				ID:      &id,
				Result:  mustMarshalJSON(HelloResult{ProtocolVersion: want, Features: []string{"stream:v7"}}),
			})
		})
		got, feats, err := sup.NegotiateProtocolV6(ctx, "p6")
		cleanup()
		if err != nil || got != want || len(feats) != 1 {
			t.Fatalf("NegotiateProtocolV6 want=%d got=%d feats=%v err=%v", want, got, feats, err)
		}
	}

	// Reject retired v4 cleanly.
	supV4, cleanupV4 := newV6MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV4, func(enc *json.Encoder, req RPCRequest) {
		id := req.ID
		_ = enc.Encode(RPCResponse{
			JSONRPC: "2.0",
			ID:      &id,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV4}),
		})
	})
	if _, _, err := supV4.NegotiateProtocolV6(ctx, "p6"); !errors.Is(err, ErrPluginProtocolV4Retired) {
		cleanupV4()
		t.Fatalf("expected ErrPluginProtocolV4Retired, got %v", err)
	}
	cleanupV4()

	// Reject retired v3 cleanly.
	supV3, cleanupV3 := newV6MockSupervisor(t, []string{CapReadSites}, ProtocolVersionV3, func(enc *json.Encoder, req RPCRequest) {
		id := req.ID
		_ = enc.Encode(RPCResponse{
			JSONRPC: "2.0",
			ID:      &id,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: ProtocolVersionV3}),
		})
	})
	if _, _, err := supV3.NegotiateProtocolV6(ctx, "p6"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV3()
		t.Fatalf("expected ErrPluginProtocolV3Retired, got %v", err)
	}
	cleanupV3()

	// Reject retired v2 cleanly.
	supV2, cleanupV2 := newV6MockSupervisor(t, []string{CapReadSites}, 2, func(enc *json.Encoder, req RPCRequest) {
		id := req.ID
		_ = enc.Encode(RPCResponse{
			JSONRPC: "2.0",
			ID:      &id,
			Result:  mustMarshalJSON(HelloResult{ProtocolVersion: 2}),
		})
	})
	if _, _, err := supV2.NegotiateProtocolV6(ctx, "p6"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV2()
		t.Fatalf("expected ErrPluginProtocolV3Retired, got %v", err)
	}
	cleanupV2()
}

func TestPluginProtocolV6IncrementalStreamExceeds1MiB(t *testing.T) {
	// Stream 6 chunks x ~256 KiB each = ~1.5 MiB total (far above 1 MiB MaxRPCMessageBytes).
	const (
		numChunks   = 6
		rowsPerCh   = 32
		payloadSize = 8 * 1024
	)
	pad := strings.Repeat("x", payloadSize)

	sup, cleanup := newV6MockSupervisor(t, []string{CapDBDriverStream}, ProtocolVersionV7, func(enc *json.Encoder, req RPCRequest) {
		var p DBQueryStreamRequest
		_ = json.Unmarshal(req.Params, &p)
		id := req.ID
		// Reply accepted first, then stream incremental notifications asynchronously.
		_ = enc.Encode(RPCResponse{
			JSONRPC: "2.0",
			ID:      &id,
			Result:  mustMarshalJSON(map[string]any{"streamId": p.StreamID, "accepted": true}),
		})
		for seq := 1; seq <= numChunks; seq++ {
			rows := make([][]any, rowsPerCh)
			for r := range rows {
				rows[r] = []any{seq*100 + r, pad}
			}
			_ = enc.Encode(RPCNotification{
				JSONRPC: "2.0",
				Method:  MethodDBQueryStreamChunk,
				Params: mustMarshalJSON(DBQueryStreamChunk{
					StreamID: p.StreamID,
					Columns:  []string{"id", "payload"},
					Rows:     rows,
					Seq:      seq,
				}),
			})
		}
		_ = enc.Encode(RPCNotification{
			JSONRPC: "2.0",
			Method:  MethodDBQueryStreamEnd,
			Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: p.StreamID, TotalRows: numChunks * rowsPerCh}),
		})
	})
	defer cleanup()

	var (
		gotChunks int
		lastSeq   int
		totalByte int
	)
	totalRows, err := sup.StreamDBQueryViaPluginV6(
		context.Background(),
		"p6",
		DBQueryStreamRequest{SQL: "SELECT id, payload FROM big_table", BatchSize: rowsPerCh, MaxRows: 1000},
		func(ch DBQueryStreamChunk) error {
			gotChunks++
			if ch.Seq != lastSeq+1 {
				return errors.New("out-of-order chunk sequence")
			}
			lastSeq = ch.Seq
			for _, row := range ch.Rows {
				if s, ok := row[1].(string); ok {
					totalByte += len(s)
				}
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamDBQueryViaPluginV6 failed: %v", err)
	}
	if totalRows != numChunks*rowsPerCh || gotChunks != numChunks {
		t.Fatalf("unexpected totals: rows=%d chunks=%d", totalRows, gotChunks)
	}
	if totalByte <= MaxRPCMessageBytes {
		t.Fatalf("expected total streamed bytes > %d, got %d", MaxRPCMessageBytes, totalByte)
	}
}

func TestPluginProtocolV6StreamGuardsAndLegacyRejection(t *testing.T) {
	ctx := context.Background()

	// 1. Reject legacy single-shot {chunks:[...]} response.
	supLegacy, cleanupLegacy := newV6MockSupervisor(t, []string{CapDBDriverStream}, ProtocolVersionV5, func(enc *json.Encoder, req RPCRequest) {
		id := req.ID
		_ = enc.Encode(RPCResponse{
			JSONRPC: "2.0",
			ID:      &id,
			Result:  mustMarshalJSON(map[string]any{"chunks": []DBQueryStreamChunk{{Rows: [][]any{{1}}, Seq: 1, Done: true}}}),
		})
	})
	if _, err := supLegacy.StreamDBQueryViaPluginV6(ctx, "p6", DBQueryStreamRequest{SQL: "SELECT 1"}, nil); err == nil || !strings.Contains(err.Error(), "legacy single-shot") {
		cleanupLegacy()
		t.Fatalf("expected legacy single-shot rejection, got %v", err)
	}
	cleanupLegacy()

	// 2. Enforce maxRows cap cleanly.
	supCap, cleanupCap := newV6MockSupervisor(t, []string{CapDBDriverStream}, ProtocolVersionV7, func(enc *json.Encoder, req RPCRequest) {
		var p DBQueryStreamRequest
		_ = json.Unmarshal(req.Params, &p)
		id := req.ID
		_ = enc.Encode(RPCResponse{JSONRPC: "2.0", ID: &id, Result: mustMarshalJSON(map[string]any{"accepted": true})})
		_ = enc.Encode(RPCNotification{
			JSONRPC: "2.0",
			Method:  MethodDBQueryStreamChunk,
			Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: p.StreamID, Rows: [][]any{{1}, {2}, {3}, {4}}, Seq: 1}),
		})
		_ = enc.Encode(RPCNotification{
			JSONRPC: "2.0",
			Method:  MethodDBQueryStreamEnd,
			Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: p.StreamID, TotalRows: 4}),
		})
	})
	if _, err := supCap.StreamDBQueryViaPluginV6(ctx, "p6", DBQueryStreamRequest{SQL: "SELECT 1", MaxRows: 2}, nil); err == nil || !strings.Contains(err.Error(), "maxRows") {
		cleanupCap()
		t.Fatalf("expected maxRows cap error, got %v", err)
	}
	cleanupCap()

	// 3. Redact error message in db.query.stream.end.
	supErr, cleanupErr := newV6MockSupervisor(t, []string{CapDBDriverStream}, ProtocolVersionV7, func(enc *json.Encoder, req RPCRequest) {
		var p DBQueryStreamRequest
		_ = json.Unmarshal(req.Params, &p)
		id := req.ID
		_ = enc.Encode(RPCResponse{JSONRPC: "2.0", ID: &id, Result: mustMarshalJSON(map[string]any{"accepted": true})})
		_ = enc.Encode(RPCNotification{
			JSONRPC: "2.0",
			Method:  MethodDBQueryStreamEnd,
			Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: p.StreamID, Error: "boom SECRET_TOKEN"}),
		})
	})
	if _, err := supErr.StreamDBQueryViaPluginV6(ctx, "p6", DBQueryStreamRequest{SQL: "SELECT 1"}, nil); err == nil || strings.Contains(err.Error(), "SECRET_TOKEN") {
		cleanupErr()
		t.Fatalf("expected redacted stream end error, got %v", err)
	}
	cleanupErr()
}
