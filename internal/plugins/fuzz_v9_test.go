package plugins

import (
	"encoding/json"
	"testing"
)

func FuzzPluginDBStreamV6(f *testing.F) {
	f.Add(MethodDBQueryStreamChunk, `{"streamId":"s-1","columns":["id"],"rows":[[1],[2]],"seq":0}`, true)
	f.Add(MethodDBQueryStreamEnd, `{"streamId":"s-1","totalRows":2}`, true)
	f.Add(MethodDBQueryStreamEnd, `{"streamId":"s-1","error":"boom"}`, true)
	f.Add(MethodDBQueryStreamChunk, `{"streamId":"s-1","rows":[]}`, false)
	f.Add(MethodDBQueryStreamChunk, `{"streamId":""}`, true)
	f.Add(MethodDBQueryStreamChunk, `not-json`, true)
	f.Add(MethodDBQueryStreamEnd, `{`, true)
	f.Add("unknown.method", `{"streamId":"s-1"}`, true)

	f.Fuzz(func(t *testing.T, method, payload string, granted bool) {
		if len(method) > 128 || len(payload) > 32<<10 {
			return
		}
		caps := []string{}
		if granted {
			caps = []string{CapDBDriverStream}
		}
		sup := &Supervisor{
			cfg: SupervisorConfig{
				OnLog: func(string, string, string) {},
			},
		}
		mp := &managedPlugin{
			plugin: DiscoveredPlugin{
				Manifest: PluginManifest{
					ID:           "fuzz-db",
					Capabilities: caps,
				},
			},
		}
		st := mp.registerStream("s-1")
		defer mp.unregisterStream("s-1", st)

		sup.handleDBStreamNotification(mp, method, json.RawMessage(payload))

		select {
		case ev := <-st.events:
			if !granted {
				t.Fatalf("handleDBStreamNotification delivered event without %s capability", CapDBDriverStream)
			}
			if !ev.isEnd && len(ev.chunk.Rows) > maxDBStreamBatchSize {
				t.Fatalf("handleDBStreamNotification delivered chunk with %d rows (> %d)", len(ev.chunk.Rows), maxDBStreamBatchSize)
			}
		default:
		}
	})
}
