package app

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/logs"
)

func TestServeMCPInitializeListAndReadOnlyGuards(t *testing.T) {
	buf := logs.NewRingBuffer(20)
	buf.Append("app", "info", "started ok")
	a := &App{logBuf: buf}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"logs_tail","arguments":{"limit":5}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"db_query","arguments":{"connId":"c1","sql":"DROP TABLE users"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"redis_cmd","arguments":{"connId":"r1","command":"FLUSHALL"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := a.ServeMCP(strings.NewReader(input), &out); err != nil {
		t.Fatalf("ServeMCP: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 responses, got %d: %s", len(lines), out.String())
	}
	var dropResp, flushResp mcpResponse
	_ = json.Unmarshal([]byte(lines[3]), &dropResp)
	_ = json.Unmarshal([]byte(lines[4]), &flushResp)
	if m, _ := dropResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected DROP TABLE rejected by MCP read-only guard: %s", lines[3])
	}
	if m, _ := flushResp.Result.(map[string]any); m["isError"] != true {
		t.Fatalf("expected FLUSHALL rejected by MCP read-only guard: %s", lines[4])
	}
}
