package app

import (
	"encoding/json"
	"testing"

	"github.com/dev0hq/dev0/internal/logs"
)

func FuzzMCPFrame(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`),
		[]byte(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`),
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"logs_tail","arguments":{"limit":5}}}`),
		[]byte(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"db_query","arguments":{"connId":"c1","sql":"DROP TABLE users"}}}`),
		[]byte(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"redis_cmd","arguments":{"connId":"r1","command":"FLUSHALL"}}}`),
		[]byte(`{"jsonrpc":"2.0","id":6,"method":"resources/list"}`),
		[]byte(`{"jsonrpc":"2.0","id":7,"method":"resources/read","params":{"uri":"dev0://logs/recent"}}`),
		[]byte(`{"jsonrpc":"2.0","id":8,"method":"prompts/list"}`),
		[]byte(`{"jsonrpc":"2.0","id":9,"method":"prompts/get","params":{"name":"diagnose_site","arguments":{"domain":"app.test"}}}`),
		[]byte(`{"jsonrpc":"2.0","id":10,"method":"prompts/get","params":{"name":"inspect_slow_query","arguments":{"connId":"c1","sql":"SELECT 1"}}}`),
		[]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`),
		[]byte(`{invalid json`),
		[]byte(`null`),
		[]byte(`{"jsonrpc":"2.0","id":"x","method":"tools/call","params":"not-an-object"}`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	buf := logs.NewRingBuffer(20)
	buf.Append("app", "info", "fuzz seed")
	a := &App{logBuf: buf}
	policy := DefaultMCPPolicy()

	f.Fuzz(func(t *testing.T, data []byte) {
		resp, notify := a.processMCPFrame(data, policy)
		if notify {
			return
		}
		if _, err := json.Marshal(resp); err != nil {
			t.Fatalf("processMCPFrame produced unmarshalable response: %v", err)
		}
	})
}
