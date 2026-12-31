package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/mcpcore"
)

func FuzzMCPv4Streamable(f *testing.F) {
	f.Add("text/event-stream, application/json;q=0.8", `{"protocolVersion":"2025-03-26"}`, "sess-1")
	f.Add("application/json;q=1.0, text/event-stream;q=0.5", `{"protocolVersion":"2024-11-05"}`, "")
	f.Add("*/*", `{"protocolVersion":"9999-01-01"}`, "abc")
	f.Add("text/event-stream;q=0", `{invalid`, "x")

	f.Fuzz(func(t *testing.T, accept, rawParams, sessionID string) {
		if len(accept) > 512 || len(rawParams) > 4096 || len(sessionID) > 256 {
			return
		}
		_ = mcpWantsSSEResponse(accept)
		ver := negotiateAppMCPProtocolVersion(json.RawMessage(rawParams))
		if ver != MCPProtocolVersionV5 && ver != MCPProtocolVersionV4 && ver != MCPProtocolVersionLegacy {
			t.Fatalf("unexpected negotiated MCP protocol version: %q", ver)
		}
		store := mcpcore.NewSessionStore(defaultMCPSessionTTL, maxInProcessMCPSessions)
		id, err := store.Create(ver)
		if err != nil {
			t.Fatalf("create session: %v", err)
		}
		if !store.Touch(id) {
			t.Fatalf("expected newly created session %q to touch", id)
		}
		_ = store.Touch(sessionID)
		_ = store.Delete(sessionID)
		store.Clear()
	})
}

func FuzzCoUpdateManifest(f *testing.F) {
	f.Add("app", `C:\tmp\dev0.exe`, "v9.0.0", "9.0.0")
	f.Add("daemon", "/tmp/dev0d\x00bad", "9.0.1-rc.1", "v9.0.1-rc.1")
	f.Add("staged", "relative/path.exe", "  10.0.0 ", "v10.0.0")
	f.Add("app", "", "", "")

	f.Fuzz(func(t *testing.T, label, path, v1, v2 string) {
		if len(label) > 64 || len(path) > 1024 || len(v1) > 128 || len(v2) > 128 {
			return
		}
		_, err := validateCoUpdatePath(label, path, false)
		if err == nil && strings.ContainsRune(path, '\x00') {
			t.Fatalf("validateCoUpdatePath accepted NUL byte in %q", path)
		}
		n1 := normalizeVersionForMatch(v1)
		n2 := normalizeVersionForMatch(v2)
		if strings.HasPrefix(n1, "v") && !strings.HasPrefix(strings.TrimPrefix(strings.TrimSpace(v1), "v"), "v") {
			t.Fatalf("normalizeVersionForMatch failed to strip single leading v: %q -> %q", v1, n1)
		}
		_ = n2
		_ = isAllASCIIDigits(v1)
	})
}
