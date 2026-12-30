package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPluginProtocolV5CapabilitiesAndManifestValidation(t *testing.T) {
	m := PluginManifest{
		ID:              "v5-stream",
		Name:            "V5 Stream Plugin",
		Version:         "1.0.0",
		ProtocolVersion: ProtocolVersionV8,
		Entry:           "bin/plugin.exe",
		SHA256:          strings.Repeat("b", 64),
		Capabilities:    []string{CapLogParser, CapDBDriverStream},
	}
	if err := ValidateManifest(m); err != nil {
		t.Fatalf("ValidateManifest v8: %v", err)
	}
	if m.EffectiveProtocolVersion() != ProtocolVersionV8 {
		t.Fatalf("expected EffectiveProtocolVersion 8, got %d", m.EffectiveProtocolVersion())
	}

	// Retired v5, v4, v3 and v2 manifests are rejected cleanly.
	v5 := m
	v5.ProtocolVersion = 5
	if err := ValidateManifest(v5); !errors.Is(err, ErrPluginProtocolV5Retired) {
		t.Fatalf("expected ErrPluginProtocolV5Retired for v5 manifest, got %v", err)
	}
	v4 := m
	v4.ProtocolVersion = 4
	if err := ValidateManifest(v4); !errors.Is(err, ErrPluginProtocolV4Retired) {
		t.Fatalf("expected ErrPluginProtocolV4Retired for v4 manifest, got %v", err)
	}
	v3 := m
	v3.ProtocolVersion = 3
	if err := ValidateManifest(v3); !errors.Is(err, ErrPluginProtocolV3Retired) {
		t.Fatalf("expected ErrPluginProtocolV3Retired for v3 manifest, got %v", err)
	}
	v2 := m
	v2.ProtocolVersion = 2
	if err := ValidateManifest(v2); !errors.Is(err, ErrPluginProtocolV3Retired) {
		t.Fatalf("expected ErrPluginProtocolV3Retired for v2 manifest, got %v", err)
	}
}

func TestPluginProtocolV5NegotiationLogParserAndDBStream(t *testing.T) {
	newMock := func(caps []string, replyProto int, methodNotFound bool) (*Supervisor, func()) {
		cInR, cInW := io.Pipe()
		cOutR, cOutW := io.Pipe()
		client := NewRPCClient(cInW, cOutR, 2*time.Second, func(s string) string {
			return strings.ReplaceAll(s, "SECRET_VAL", "[REDACTED]")
		})
		sup := NewSupervisor(SupervisorConfig{
			Redact: func(s string) string { return strings.ReplaceAll(s, "SECRET_VAL", "[REDACTED]") },
		})
		mp := &managedPlugin{
			plugin: DiscoveredPlugin{
				Manifest: PluginManifest{
					ID:              "p5",
					Name:            "Mock V5",
					Version:         "1.0.0",
					ProtocolVersion: replyProto,
					Capabilities:    caps,
				},
			},
			client:          client,
			stderr:          newRedactingWriter("p5", defaultMaxStderrBytes, func(s string) string { return s }, nil),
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
		sup.plugins["p5"] = mp
		go func() {
			dec := json.NewDecoder(cInR)
			enc := json.NewEncoder(cOutW)
			for {
				var req RPCRequest
				if err := dec.Decode(&req); err != nil {
					return
				}
				var resp RPCResponse
				resp.JSONRPC = "2.0"
				idCopy := req.ID
				resp.ID = &idCopy
				switch req.Method {
				case MethodPluginHello:
					if methodNotFound {
						resp.Error = &RPCError{Code: rpcErrMethodNotFound, Message: "not found"}
					} else {
						resp.Result, _ = json.Marshal(HelloResult{ProtocolVersion: replyProto, Features: []string{"stream"}})
					}
				case MethodLogParse:
					resp.Result, _ = json.Marshal(map[string]any{
						"entries": []ParsedLogLine{
							{Timestamp: "2026-01-01T00:00:00Z", Level: "error", Message: "failed token=SECRET_VAL", Fields: map[string]string{"k": "SECRET_VAL"}},
						},
					})
				case MethodDBQueryStream:
					var p DBQueryStreamRequest
					_ = json.Unmarshal(req.Params, &p)
					_ = enc.Encode(RPCNotification{
						JSONRPC: "2.0",
						Method:  MethodDBQueryStreamChunk,
						Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: p.StreamID, Columns: []string{"id", "name"}, Rows: [][]any{{1, "alice"}, {2, "bob"}}, Seq: 1}),
					})
					_ = enc.Encode(RPCNotification{
						JSONRPC: "2.0",
						Method:  MethodDBQueryStreamChunk,
						Params:  mustMarshalJSON(DBQueryStreamChunk{StreamID: p.StreamID, Columns: []string{"id", "name"}, Rows: [][]any{{3, "carol"}}, Seq: 2, Done: true}),
					})
					_ = enc.Encode(RPCNotification{
						JSONRPC: "2.0",
						Method:  MethodDBQueryStreamEnd,
						Params:  mustMarshalJSON(DBQueryStreamEnd{StreamID: p.StreamID, TotalRows: 3}),
					})
					resp.Result, _ = json.Marshal(map[string]any{"streamId": p.StreamID, "accepted": true})
				default:
					resp.Error = &RPCError{Code: rpcErrMethodNotFound, Message: "unknown"}
				}
				if err := enc.Encode(resp); err != nil {
					return
				}
			}
		}()
		cleanup := func() {
			_ = client.Close()
			_ = cInR.Close()
			_ = cOutW.Close()
		}
		return sup, cleanup
	}

	ctx := context.Background()

	// Negotiate v10/v9/v8 cleanly.
	for _, want := range []int{ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8} {
		sup, cleanup := newMock([]string{CapLogParser, CapDBDriverStream}, want, false)
		got, _, err := sup.NegotiateProtocolV7(ctx, "p5")
		if err != nil || got != want {
			cleanup()
			t.Fatalf("NegotiateProtocolV7 want %d got %d err=%v", want, got, err)
		}
		cleanup()
	}

	// Reject legacy v7, v5, v4, v3, missing plugin.hello (-32601), and v2.
	supV7, cleanupV7 := newMock([]string{CapReadSites}, ProtocolVersionV7, false)
	if _, _, err := supV7.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV7Retired) {
		cleanupV7()
		t.Fatalf("expected ErrPluginProtocolV7Retired on protocolVersion=7, got %v", err)
	}
	cleanupV7()

	supV5, cleanupV5 := newMock([]string{CapReadSites}, ProtocolVersionV5, false)
	if _, _, err := supV5.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV5Retired) {
		cleanupV5()
		t.Fatalf("expected ErrPluginProtocolV5Retired on protocolVersion=5, got %v", err)
	}
	cleanupV5()

	supV4, cleanupV4 := newMock([]string{CapReadSites}, ProtocolVersionV4, false)
	if _, _, err := supV4.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV4Retired) {
		cleanupV4()
		t.Fatalf("expected ErrPluginProtocolV4Retired on protocolVersion=4, got %v", err)
	}
	cleanupV4()

	supV3, cleanupV3 := newMock([]string{CapReadSites}, ProtocolVersionV3, false)
	if _, _, err := supV3.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV3()
		t.Fatalf("expected ErrPluginProtocolV3Retired on protocolVersion=3, got %v", err)
	}
	cleanupV3()

	supMissing, cleanupMissing := newMock([]string{CapReadSites}, 2, true)
	if _, _, err := supMissing.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV7Retired) {
		cleanupMissing()
		t.Fatalf("expected ErrPluginProtocolV7Retired on -32601, got %v", err)
	}
	cleanupMissing()

	supV2, cleanupV2 := newMock([]string{CapReadSites}, 2, false)
	if _, _, err := supV2.NegotiateProtocolV7(ctx, "p5"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV2()
		t.Fatalf("expected ErrPluginProtocolV3Retired on protocolVersion=2, got %v", err)
	}
	cleanupV2()

	// Verify log:parser redaction and db:driver:stream chunk delivery.
	sup, cleanup := newMock([]string{CapLogParser, CapDBDriverStream}, ProtocolVersionV5, false)
	defer cleanup()

	entries, err := sup.ParseLogsViaPlugin(ctx, "p5", LogParseRequest{Source: "nginx", Lines: []string{"err SECRET_VAL"}})
	if err != nil || len(entries) != 1 {
		t.Fatalf("ParseLogsViaPlugin got=%+v err=%v", entries, err)
	}
	if strings.Contains(entries[0].Message, "SECRET_VAL") || strings.Contains(entries[0].Fields["k"], "SECRET_VAL") {
		t.Fatalf("expected redacted log entries, got %+v", entries[0])
	}

	var chunks []DBQueryStreamChunk
	streamCtx, streamCancel := context.WithTimeout(ctx, 5*time.Second)
	defer streamCancel()
	rows, err := sup.StreamDBQueryViaPlugin(streamCtx, "p5", DBQueryStreamRequest{SQL: "SELECT id, name FROM users"}, func(c DBQueryStreamChunk) error {
		chunks = append(chunks, c)
		return nil
	})
	if err != nil || rows != 3 || len(chunks) != 2 || !chunks[1].Done {
		t.Fatalf("StreamDBQueryViaPlugin rows=%d chunks=%+v err=%v", rows, chunks, err)
	}

	// Capability denial checks.
	supNoCap, cleanupNoCap := newMock([]string{CapReadSites}, ProtocolVersionV5, false)
	defer cleanupNoCap()
	if _, err := supNoCap.ParseLogsViaPlugin(ctx, "p5", LogParseRequest{Lines: []string{"hi"}}); err == nil {
		t.Fatal("expected log:parser capability denial")
	}
	if _, err := supNoCap.StreamDBQueryViaPlugin(ctx, "p5", DBQueryStreamRequest{SQL: "SELECT 1"}, nil); err == nil {
		t.Fatal("expected db:driver:stream capability denial")
	}
}

func TestApplySelfRLimitFromEnvNoOpForHost(t *testing.T) {
	t.Setenv("DEV0_PLUGIN", "")
	t.Setenv("DEV0_PLUGIN_MEMORY_LIMIT_BYTES", "1024")
	if err := ApplySelfRLimitFromEnv(); err != nil {
		t.Fatalf("expected no-op when DEV0_PLUGIN unset, got %v", err)
	}
	if _, ok := os.LookupEnv("DEV0_PLUGIN_NOT_SET_CHECK"); ok {
		t.Fatal("unexpected env state")
	}
}

func TestSupervisorStartNegotiatesV5AndPreservesFeatures(t *testing.T) {
	// Verify NegotiateProtocolV5 records features into PluginStatus snapshot.
	cInR, cInW := io.Pipe()
	cOutR, cOutW := io.Pipe()
	defer func() { _ = cInR.Close(); _ = cOutW.Close() }()
	client := NewRPCClient(cInW, cOutR, 2*time.Second, func(s string) string { return s })
	defer func() { _ = client.Close() }()
	sup := NewSupervisor(SupervisorConfig{})
	mp := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:              "feat-v5",
				Name:            "Feat V5",
				Version:         "1.0.0",
				ProtocolVersion: ProtocolVersionV4,
				Capabilities:    []string{CapLogParser, CapDBDriverStream},
			},
		},
		client:          client,
		stderr:          newRedactingWriter("feat-v5", defaultMaxStderrBytes, func(s string) string { return s }, nil),
		state:           StateRunning,
		protocolVersion: ProtocolVersionV4,
	}
	sup.plugins["feat-v5"] = mp
	go func() {
		dec := json.NewDecoder(cInR)
		enc := json.NewEncoder(cOutW)
		var req RPCRequest
		if err := dec.Decode(&req); err != nil {
			return
		}
		idCopy := req.ID
		res, _ := json.Marshal(HelloResult{ProtocolVersion: ProtocolVersionV8, Features: []string{"log:parser", "db:driver:stream"}})
		_ = enc.Encode(RPCResponse{JSONRPC: "2.0", ID: &idCopy, Result: res})
	}()
	ver, features, err := sup.NegotiateProtocolV7(context.Background(), "feat-v5")
	if err != nil || ver != ProtocolVersionV8 || len(features) != 2 {
		t.Fatalf("NegotiateProtocolV7: ver=%d features=%v err=%v", ver, features, err)
	}
	// Verify status snapshot reflects negotiated version and features without needing cmd.Process.
	mp.mu.Lock()
	gotVer := mp.protocolVersion
	gotFeats := append([]string(nil), mp.features...)
	mp.mu.Unlock()
	if gotVer != ProtocolVersionV8 || len(gotFeats) != 2 || gotFeats[0] != "log:parser" {
		t.Fatalf("unexpected managedPlugin state: ver=%d features=%v", gotVer, gotFeats)
	}
}
