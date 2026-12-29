package plugins

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func FuzzPluginProtocolV7(f *testing.F) {
	f.Add(MethodDBQueryStreamCancel, `{"streamId":"s-1","reason":"user cancel"}`)
	f.Add(MethodDBQueryStreamCredit, `{"streamId":"s-1","credits":4}`)
	f.Add("db.query.stream.chunk", `{"streamId":"s-1","columns":["id"],"rows":[[1]]}`)
	f.Add("db.query.stream.end", `{"streamId":"s-1","totalRows":1}`)
	f.Add("unknown.method", `{}`)

	f.Fuzz(func(t *testing.T, method, rawParams string) {
		if len(method) > 128 || len(rawParams) > 16384 {
			return
		}
		params := json.RawMessage(rawParams)
		switch method {
		case MethodDBQueryStreamCancel:
			var p DBQueryStreamCancelParams
			_ = json.Unmarshal(params, &p)
		case MethodDBQueryStreamCredit:
			var p DBQueryStreamCreditParams
			_ = json.Unmarshal(params, &p)
		case "db.query.stream.chunk":
			var p DBQueryStreamChunk
			_ = json.Unmarshal(params, &p)
		case "db.query.stream.end":
			var p DBQueryStreamEnd
			_ = json.Unmarshal(params, &p)
		}

		// Exercise non-blocking stream delivery and cancellation on a synthetic managedPlugin.
		client := NewRPCClient(nopWriteCloser{io.Discard}, bytes.NewReader(nil), 0, nil)
		defer func() { _ = client.Close() }()
		sup := NewSupervisor(SupervisorConfig{})
		mp := &managedPlugin{
			client: client,
			plugin: DiscoveredPlugin{
				Manifest: PluginManifest{
					ID:           "fuzz-plugin",
					Capabilities: []string{CapDBDriverStream},
				},
			},
		}
		st := mp.registerStream("s-1")
		sup.handleDBStreamNotification(mp, method, params)
		mp.unregisterStream("s-1", st)
		// Second cancel/unregister must be safe and idempotent.
		st.cancel()
		mp.unregisterStream("s-1", st)
	})
}
