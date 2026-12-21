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
		{},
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

// FuzzPluginPanelSchema exercises ParseAndValidatePanelSchema with arbitrary JSON bytes
// to verify strict unknown-field rejection, bounds enforcement, and panic safety.
func FuzzPluginPanelSchema(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"title":"Queue Monitor","cards":[{"id":"jobs","label":"Jobs","value":"42","tone":"ok"}],"tables":[{"id":"t1","title":"Recent","columns":["ID","Status"],"rows":[["1","done"]]}],"actions":[{"id":"flush","label":"Flush","method":"queue.flush","tone":"danger"}]}`),
		[]byte(`{"title":"Bad","html":"<script>alert(1)</script>"}`),
		[]byte(`{"title":"RowMismatch","tables":[{"id":"t1","columns":["A","B"],"rows":[["only-one"]]}]}`),
		[]byte(`{"title":"BadTone","cards":[{"id":"c1","label":"L","value":"V","tone":"rainbow"}]}`),
		[]byte(`{"title":"Ctrl\u0000Byte"}`),
		[]byte(`{}`),
		[]byte(`not-json`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > MaxRPCMessageBytes {
			return
		}
		schema, err := ParseAndValidatePanelSchema(data)
		if err != nil {
			return
		}
		if len(schema.Cards) > MaxPanelCards || len(schema.Tables) > MaxPanelTables || len(schema.Actions) > MaxPanelActions {
			t.Fatalf("validated panel schema exceeded item caps")
		}
		if hasControlChars(schema.Title) {
			t.Fatalf("validated panel schema title contains control chars")
		}
		for _, tbl := range schema.Tables {
			if len(tbl.Columns) == 0 || len(tbl.Columns) > MaxPanelColumns || len(tbl.Rows) > MaxPanelRows {
				t.Fatalf("validated panel table %q exceeded bounds", tbl.ID)
			}
			for _, row := range tbl.Rows {
				if len(row) != len(tbl.Columns) {
					t.Fatalf("validated panel table %q row length %d != columns %d", tbl.ID, len(row), len(tbl.Columns))
				}
			}
		}
	})
}
