package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

func FuzzPluginProtocolV8(f *testing.F) {
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"method":"plugin.hello","params":{"protocolVersion":8}}`), 8, `["stream-v2"]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":7,"features":["cancel"]}}`), 7, `["cancel"]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":6}}`), 6, `[]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":5}}`), 5, `[]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":4}}`), 4, `[]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":3}}`), 3, `[]`)
	f.Add([]byte(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":99}}`), 99, `[]`)
	f.Add([]byte(`not-json`), 0, `{bad`)

	f.Fuzz(func(t *testing.T, frame []byte, protoVer int, rawFeatures string) {
		if len(frame) > 16384 || len(rawFeatures) > 2048 {
			return
		}
		if req, err := ParseRPCRequest(frame); err == nil {
			if _, eErr := EncodeRPCFrame(req); eErr != nil {
				t.Fatalf("EncodeRPCFrame failed on valid RPCRequest: %v", eErr)
			}
		}
		if resp, err := ParseRPCResponse(frame); err == nil {
			if _, eErr := EncodeRPCFrame(resp); eErr != nil {
				t.Fatalf("EncodeRPCFrame failed on valid RPCResponse: %v", eErr)
			}
		}

		// NegotiateProtocolV8 via synchronous in-memory io.Pipe responder with clean teardown.
		var features []string
		_ = json.Unmarshal([]byte(rawFeatures), &features)

		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() { _ = outW.Close() }()
			var req RPCRequest
			if err := json.NewDecoder(inR).Decode(&req); err != nil {
				return
			}
			res := HelloResult{
				ProtocolVersion: protoVer,
				Features:        features,
			}
			resRaw, err := json.Marshal(res)
			if err != nil {
				return
			}
			id := req.ID
			b, err := EncodeRPCFrame(RPCResponse{
				JSONRPC: JSONRPCVersion,
				ID:      &id,
				Result:  resRaw,
			})
			if err != nil {
				return
			}
			_, _ = outW.Write(b)
		}()

		client := NewRPCClient(inW, outR, time.Second, nil)
		sup := &Supervisor{
			plugins: map[string]*managedPlugin{
				"fuzz-p": {
					client: client,
					plugin: DiscoveredPlugin{
						Manifest: PluginManifest{
							ID:           "fuzz-p",
							Capabilities: []string{CapDBDriverStream},
						},
					},
				},
			},
		}

		gotVer, _, err := sup.NegotiateProtocolV8(context.Background(), "fuzz-p")
		_ = client.Close()
		_ = inR.Close()
		_ = outR.Close()
		<-done

		switch protoVer {
		case ProtocolVersionV10, ProtocolVersionV9, ProtocolVersionV8:
			if err != nil {
				t.Fatalf("NegotiateProtocolV10 rejected supported version %d: %v", protoVer, err)
			}
			if gotVer != protoVer {
				t.Fatalf("NegotiateProtocolV10 returned %d, want %d", gotVer, protoVer)
			}
		case ProtocolVersionV7:
			if !errors.Is(err, ErrPluginProtocolV7Retired) {
				t.Fatalf("NegotiateProtocolV10(%d) err = %v, want ErrPluginProtocolV7Retired", protoVer, err)
			}
		case ProtocolVersionV6:
			if !errors.Is(err, ErrPluginProtocolV6Retired) {
				t.Fatalf("NegotiateProtocolV10(%d) err = %v, want ErrPluginProtocolV6Retired", protoVer, err)
			}
		case ProtocolVersionV5:
			if !errors.Is(err, ErrPluginProtocolV5Retired) {
				t.Fatalf("NegotiateProtocolV9(%d) err = %v, want ErrPluginProtocolV5Retired", protoVer, err)
			}
		case ProtocolVersionV4:
			if !errors.Is(err, ErrPluginProtocolV4Retired) {
				t.Fatalf("NegotiateProtocolV9(%d) err = %v, want ErrPluginProtocolV4Retired", protoVer, err)
			}
		default:
			if protoVer <= ProtocolVersionV3 {
				if !errors.Is(err, ErrPluginProtocolV3Retired) {
					t.Fatalf("NegotiateProtocolV9(%d) err = %v, want ErrPluginProtocolV3Retired", protoVer, err)
				}
			} else if err == nil {
				t.Fatalf("NegotiateProtocolV9 accepted unsupported version %d", protoVer)
			}
		}
	})
}
