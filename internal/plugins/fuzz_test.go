package plugins

import (
	"bufio"
	"bytes"
	"testing"
)

func FuzzPluginJSONRPC(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"jsonrpc":"2.0","id":1,"result":{"ok":true}}`),
		[]byte(`{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"not found"}}`),
		[]byte(`{"jsonrpc":"2.0","id":3,"method":"ping","params":{}}`),
		[]byte(`{"jsonrpc":"1.0","id":1,"result":{}}`),
		[]byte(`{"jsonrpc":"2.0","id":1}`),
		[]byte(`{"jsonrpc":"2.0","id":1,"result":1,"error":{"code":1,"message":"x"}}`),
		[]byte(`not-json`),
		[]byte{},
		append(bytes.Repeat([]byte("a"), 1024), '\n'),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxRPCMessageBytes+4096 {
			return
		}
		_, _ = ParseRPCResponse(data)
		_, _ = ParseRPCRequest(data)
		line, err := ReadBoundedLine(bufio.NewReader(bytes.NewReader(data)), MaxRPCMessageBytes)
		if err == nil && len(line) > MaxRPCMessageBytes {
			t.Fatalf("ReadBoundedLine returned %d bytes > %d", len(line), MaxRPCMessageBytes)
		}
	})
}
