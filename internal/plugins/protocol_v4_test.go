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

func TestPluginProtocolV4CapabilitiesAndValidation(t *testing.T) {
	m := PluginManifest{
		ID:              "v4-helper",
		Name:            "V4 Helper",
		Version:         "1.0.0",
		ProtocolVersion: ProtocolVersionV6,
		Entry:           "bin/plugin.exe",
		SHA256:          strings.Repeat("a", 64),
		Capabilities:    []string{CapUITab, CapFormatterSQL, CapFormatterRedis, CapMCPTool},
	}
	if err := ValidateManifest(m); err != nil {
		t.Fatalf("ValidateManifest v6: %v", err)
	}
	if m.EffectiveProtocolVersion() != ProtocolVersionV6 {
		t.Fatalf("expected EffectiveProtocolVersion 6, got %d", m.EffectiveProtocolVersion())
	}

	if err := ValidateTabCapability(m.Capabilities, PluginTabSpec{ID: "my-tab", Title: "My Tab", Route: "/my-tab"}); err != nil {
		t.Fatalf("ValidateTabCapability: %v", err)
	}
	if err := ValidateTabCapability([]string{CapReadSites}, PluginTabSpec{ID: "my-tab", Title: "My Tab"}); err == nil {
		t.Fatal("expected missing ui:tab capability rejected")
	}
	if err := (PluginTabSpec{ID: "my-tab", Title: "My Tab", Route: "../bad"}).Validate(); err == nil {
		t.Fatal("expected traversal route rejected")
	}
	if err := (PluginMCPToolSpec{Name: "sql.explain", Description: "Explain SQL"}).Validate(); err != nil {
		t.Fatalf("PluginMCPToolSpec.Validate: %v", err)
	}
}

func TestPluginProtocolV4NegotiationAndRPCs(t *testing.T) {
	newMockSupervisor := func(caps []string, replyProto int) (*Supervisor, func()) {
		cInR, cInW := io.Pipe()
		cOutR, cOutW := io.Pipe()
		client := NewRPCClient(cInW, cOutR, 2*time.Second, func(s string) string { return s })
		sup := NewSupervisor(SupervisorConfig{})
		sup.plugins["p1"] = &managedPlugin{
			plugin: DiscoveredPlugin{
				Manifest: PluginManifest{
					ID:              "p1",
					Name:            "Mock",
					Version:         "1.0.0",
					ProtocolVersion: replyProto,
					Capabilities:    caps,
				},
			},
			client:          client,
			state:           StateRunning,
			protocolVersion: replyProto,
		}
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
					if replyProto == 2 {
						resp.Error = &RPCError{Code: rpcErrMethodNotFound, Message: "not found"}
					} else {
						resp.Result, _ = json.Marshal(HelloResult{ProtocolVersion: replyProto, Features: []string{"fmt"}})
					}
				case MethodFormatterSQL:
					resp.Result, _ = json.Marshal(map[string]string{"formatted": "SELECT 1;"})
				case MethodFormatterRedis:
					resp.Result, _ = json.Marshal(map[string]string{"formatted": `{"ok": true}`})
				case MethodMCPToolList:
					resp.Result, _ = json.Marshal(map[string]any{"tools": []PluginMCPToolSpec{{Name: "demo.tool", Description: "Demo"}}})
				case MethodMCPToolCall:
					resp.Result, _ = json.Marshal(map[string]string{"status": "ok"})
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
	// Negotiate v6 succeeds cleanly.
	sup, cleanup := newMockSupervisor([]string{CapFormatterSQL, CapFormatterRedis, CapMCPTool}, ProtocolVersionV6)
	got, _, err := sup.NegotiateProtocolV7(ctx, "p1")
	if err != nil || got != ProtocolVersionV6 {
		cleanup()
		t.Fatalf("negotiate want %d got %d err=%v", ProtocolVersionV6, got, err)
	}
	sqlOut, err := sup.FormatSQLViaPlugin(ctx, "p1", "select 1")
	if err != nil || sqlOut != "SELECT 1;" {
		cleanup()
		t.Fatalf("FormatSQLViaPlugin got=%q err=%v", sqlOut, err)
	}
	redOut, err := sup.FormatRedisViaPlugin(ctx, "p1", `{"ok":true}`)
	if err != nil || redOut != `{"ok": true}` {
		cleanup()
		t.Fatalf("FormatRedisViaPlugin got=%q err=%v", redOut, err)
	}
	tools, err := sup.ListMCPToolsViaPlugin(ctx, "p1")
	if err != nil || len(tools) != 1 || tools[0].Name != "demo.tool" {
		cleanup()
		t.Fatalf("ListMCPToolsViaPlugin got=%+v err=%v", tools, err)
	}
	res, err := sup.CallMCPToolViaPlugin(ctx, "p1", "demo.tool", map[string]any{"x": 1})
	if err != nil || !strings.Contains(string(res), `"ok"`) {
		cleanup()
		t.Fatalf("CallMCPToolViaPlugin got=%s err=%v", string(res), err)
	}
	cleanup()

	// Retired v3 plugin rejected cleanly.
	supV3, cleanupV3 := newMockSupervisor([]string{CapReadSites}, ProtocolVersionV3)
	if _, _, err := supV3.NegotiateProtocolV7(ctx, "p1"); !errors.Is(err, ErrPluginProtocolV3Retired) {
		cleanupV3()
		t.Fatalf("expected ErrPluginProtocolV3Retired, got %v", err)
	}
	cleanupV3()

	// Retired v2 plugin (-32601) rejected cleanly with ErrPluginProtocolV5Retired.
	supV2, cleanupV2 := newMockSupervisor([]string{CapReadSites}, 2)
	if _, _, err := supV2.NegotiateProtocolV7(ctx, "p1"); !errors.Is(err, ErrPluginProtocolV5Retired) {
		cleanupV2()
		t.Fatalf("expected ErrPluginProtocolV5Retired, got %v", err)
	}
	cleanupV2()

	// Capability denial check.
	supNoCap, cleanup := newMockSupervisor([]string{CapReadSites}, ProtocolVersionV4)
	defer cleanup()
	if _, err := supNoCap.FormatSQLViaPlugin(ctx, "p1", "select 1"); err == nil {
		t.Fatal("expected formatter:sql denial")
	}
	if _, err := supNoCap.ListMCPToolsViaPlugin(ctx, "p1"); err == nil {
		t.Fatal("expected mcp:tool denial")
	}
}
