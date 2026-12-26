package app

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

func TestInProcessMCPHubV4StreamableHTTPSessionsAndModes(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.MCP.Enabled = true
	db, err := store.Open(p.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	a, err := newAppWithDepsOptions(p, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.host.CloseAll() })

	st, token, err := a.StartMCPLoopbackServer(MCPModeReadOnly)
	if err != nil {
		t.Fatalf("StartMCPLoopbackServer: %v", err)
	}
	defer func() { _ = a.StopMCPLoopbackServer() }()

	// 1. Initialize negotiates 2025-03-26 and sets Mcp-Session-Id.
	initReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	initReq.Header.Set("Authorization", "Bearer "+token)
	initReq.Header.Set("Content-Type", "application/json")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	initBody, _ := io.ReadAll(initResp.Body)
	_ = initResp.Body.Close()
	sessID := initResp.Header.Get(MCPSessionHeader)
	if initResp.StatusCode != http.StatusOK || sessID == "" || !strings.Contains(string(initBody), MCPProtocolVersionV4) {
		t.Fatalf("unexpected v4 initialize: status=%d sess=%q body=%s", initResp.StatusCode, sessID, string(initBody))
	}

	// 2. Host & Origin loopback defense.
	badHostReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	badHostReq.Host = "evil.example"
	badHostReq.Header.Set("Authorization", "Bearer "+token)
	badHostResp, err := http.DefaultClient.Do(badHostReq)
	if err != nil || badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host, got %v err=%v", badHostResp, err)
	}
	_ = badHostResp.Body.Close()

	// 3. SSE streaming response mode on POST /mcp.
	ssePost, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
	ssePost.Header.Set("Authorization", "Bearer "+token)
	ssePost.Header.Set(MCPSessionHeader, sessID)
	ssePost.Header.Set("Accept", "text/event-stream")
	ssePostResp, err := http.DefaultClient.Do(ssePost)
	if err != nil {
		t.Fatal(err)
	}
	sseBytes, _ := io.ReadAll(ssePostResp.Body)
	_ = ssePostResp.Body.Close()
	if !strings.Contains(ssePostResp.Header.Get("Content-Type"), "text/event-stream") || !strings.Contains(string(sseBytes), "event: message") {
		t.Fatalf("expected SSE message response mode, ct=%q body=%s", ssePostResp.Header.Get("Content-Type"), string(sseBytes))
	}

	// 4. GET /mcp receives live tools/list_changed & resources/updated broadcasts.
	getCtx, getCancel := context.WithCancel(context.Background())
	defer getCancel()
	getReq, _ := http.NewRequestWithContext(getCtx, http.MethodGet, st.URL, nil)
	getReq.Header.Set("Authorization", "Bearer "+token)
	getReq.Header.Set(MCPSessionHeader, sessID)
	getReq.Header.Set("Accept", "text/event-stream")
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil || getResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /mcp failed: resp=%v err=%v", getResp, err)
	}
	defer func() { _ = getResp.Body.Close() }()
	if n := a.NotifyMCPToolsListChanged(); n != 1 {
		t.Fatalf("expected 1 subscriber notified for tools/list_changed, got %d", n)
	}
	if n := a.NotifyMCPResourcesUpdated("dev0://services"); n != 1 {
		t.Fatalf("expected 1 subscriber notified for resources/updated, got %d", n)
	}
	sc := bufio.NewScanner(getResp.Body)
	var lines []string
	for len(lines) < 2 && sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); strings.HasPrefix(line, "data: ") {
			lines = append(lines, line)
		}
	}
	if len(lines) != 2 || !strings.Contains(lines[0], MCPNotifyToolsListChanged) || !strings.Contains(lines[1], "dev0://services") {
		t.Fatalf("unexpected GET /mcp SSE lines: %v", lines)
	}

	// 5. DELETE /mcp terminates the session; follow-up requests return 404.
	delReq, _ := http.NewRequest(http.MethodDelete, st.URL, nil)
	delReq.Header.Set("Authorization", "Bearer "+token)
	delReq.Header.Set(MCPSessionHeader, sessID)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE /mcp expected 204, got %v err=%v", delResp, err)
	}
	_ = delResp.Body.Close()

	staleReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`))
	staleReq.Header.Set("Authorization", "Bearer "+token)
	staleReq.Header.Set(MCPSessionHeader, sessID)
	staleResp, err := http.DefaultClient.Do(staleReq)
	if err != nil || staleResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for terminated session, got %v err=%v", staleResp, err)
	}
	_ = staleResp.Body.Close()

	// 6. Legacy 2024-11-05 negotiation still succeeds when explicitly requested.
	legReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`))
	legReq.Header.Set("Authorization", "Bearer "+token)
	legResp, err := http.DefaultClient.Do(legReq)
	if err != nil {
		t.Fatal(err)
	}
	legBody, _ := io.ReadAll(legResp.Body)
	_ = legResp.Body.Close()
	if !strings.Contains(string(legBody), MCPProtocolVersionLegacy) {
		t.Fatalf("expected legacy 2024-11-05 negotiated, got %s", string(legBody))
	}

	// 7. Helper check.
	if DaemonOwnDataPlane(config.DaemonConfig{Enabled: false, OwnDataPlane: true}) {
		t.Fatal("DaemonOwnDataPlane must be false when daemon disabled")
	}
	if DaemonOwnDataPlane(config.DaemonConfig{Enabled: true, OwnDataPlane: false}) {
		t.Fatal("DaemonOwnDataPlane must be false when ownDataPlane disabled")
	}
	if !DaemonOwnDataPlane(config.DaemonConfig{Enabled: true, OwnDataPlane: true}) {
		t.Fatal("DaemonOwnDataPlane must be true when daemon enabled and ownDataPlane true")
	}
}
