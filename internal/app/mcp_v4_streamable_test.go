package app

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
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
	cfg.Daemon.OwnMCP = false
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

	// 1. Initialize negotiates 2025-06-18 by default and sets Mcp-Session-Id.
	initReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	initReq.Header.Set("Authorization", "Bearer "+token)
	initReq.Header.Set("Content-Type", "application/json")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	initBody, _ := io.ReadAll(initResp.Body)
	_ = initResp.Body.Close()
	sessID := initResp.Header.Get(MCPSessionHeader)
	if initResp.StatusCode != http.StatusOK || sessID == "" || !strings.Contains(string(initBody), MCPProtocolVersionV5) {
		t.Fatalf("unexpected v5 initialize: status=%d sess=%q body=%s", initResp.StatusCode, sessID, string(initBody))
	}

	// 1b. Retired /mcp/events endpoint is no longer registered (404).
	evReq, _ := http.NewRequest(http.MethodGet, st.URL+"/events", nil)
	evReq.Header.Set("Authorization", "Bearer "+token)
	evResp, err := http.DefaultClient.Do(evReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = evResp.Body.Close()
	if evResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected retired /mcp/events to return 404, got %d", evResp.StatusCode)
	}

	// 1c. 2025-03-26 negotiation remains accepted.
	v4Req, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":10,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	v4Req.Header.Set("Authorization", "Bearer "+token)
	v4Resp, err := http.DefaultClient.Do(v4Req)
	if err != nil {
		t.Fatal(err)
	}
	v4Body, _ := io.ReadAll(v4Resp.Body)
	_ = v4Resp.Body.Close()
	if !strings.Contains(string(v4Body), MCPProtocolVersionV4) {
		t.Fatalf("expected 2025-03-26 negotiated, got %s", string(v4Body))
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

	// 7. Accept q= quality weight negotiation + Last-Event-ID replay + resources/subscribe filtering.
	qReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":6,"method":"tools/list"}`))
	qReq.Header.Set("Authorization", "Bearer "+token)
	qReq.Header.Set("Accept", "text/event-stream;q=0.5, application/json;q=0.9")
	qResp, err := http.DefaultClient.Do(qReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(qResp.Body)
	_ = qResp.Body.Close()
	if strings.Contains(qResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected JSON when application/json has higher q=, got ct=%q", qResp.Header.Get("Content-Type"))
	}

	subInit, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	subInit.Header.Set("Authorization", "Bearer "+token)
	subInitResp, err := http.DefaultClient.Do(subInit)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(subInitResp.Body)
	_ = subInitResp.Body.Close()
	subSess := subInitResp.Header.Get(MCPSessionHeader)

	badSub, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":8,"method":"resources/subscribe","params":{"uri":"dev0://nonexistent"}}`))
	badSub.Header.Set("Authorization", "Bearer "+token)
	badSub.Header.Set(MCPSessionHeader, subSess)
	badSubResp, err := http.DefaultClient.Do(badSub)
	if err != nil {
		t.Fatal(err)
	}
	badSubBody, _ := io.ReadAll(badSubResp.Body)
	_ = badSubResp.Body.Close()
	if !strings.Contains(string(badSubBody), "-32002") {
		t.Fatalf("expected -32002 for unknown resource subscribe, got %s", string(badSubBody))
	}

	okSub, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"resources/subscribe","params":{"uri":"dev0://sites"}}`))
	okSub.Header.Set("Authorization", "Bearer "+token)
	okSub.Header.Set(MCPSessionHeader, subSess)
	okSubResp, err := http.DefaultClient.Do(okSub)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(okSubResp.Body)
	_ = okSubResp.Body.Close()

	// Replay from Last-Event-ID: 1 must include event 2 (dev0://services was filtered out for subSess, emit dev0://sites).
	a.NotifyMCPResourcesUpdated("dev0://sites")
	repCtx, repCancel := context.WithCancel(context.Background())
	defer repCancel()
	repReq, _ := http.NewRequestWithContext(repCtx, http.MethodGet, st.URL, nil)
	repReq.Header.Set("Authorization", "Bearer "+token)
	repReq.Header.Set(MCPSessionHeader, subSess)
	repReq.Header.Set("Accept", "text/event-stream")
	repReq.Header.Set("Last-Event-ID", "1")
	repResp, err := http.DefaultClient.Do(repReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repResp.Body.Close() }()
	repSc := bufio.NewScanner(repResp.Body)
	var repBlock []string
	for repSc.Scan() {
		line := strings.TrimSpace(repSc.Text())
		if line == "" {
			if len(repBlock) > 0 {
				break
			}
			continue
		}
		repBlock = append(repBlock, line)
	}
	repJoined := strings.Join(repBlock, "\n")
	if !strings.Contains(repJoined, "event: message") || !strings.Contains(repJoined, "id: ") || !strings.Contains(repJoined, "dev0://sites") {
		t.Fatalf("expected replayed event: message with id and dev0://sites, got %q", repJoined)
	}

	// 8. Helper check.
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

func TestStopMCPLoopbackServerRaceWithSubscribeCancel(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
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

	h := a.mcpHub()
	for range 50 {
		sessID, err := h.ensureSessions().Create(MCPProtocolVersionV4)
		if err != nil {
			t.Fatal(err)
		}
		_, cancel, err := h.subscribeNotifyForSession(sessID)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			cancel()
		}()
		go func() {
			defer wg.Done()
			_ = a.StopMCPLoopbackServer()
		}()
		wg.Wait()
	}
}

func TestInProcessStatelessSSEPerConnectionKeys(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.MCP.Enabled = true
	cfg.Daemon.OwnMCP = false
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

	h := a.mcpHub()
	k1, ch1, cancel1, err := h.subscribeNotifyWithKey("")
	if err != nil {
		t.Fatal(err)
	}
	k2, ch2, cancel2, err := h.subscribeNotifyWithKey("")
	if err != nil {
		t.Fatal(err)
	}
	if k1 == "" || k2 == "" || k1 == k2 {
		t.Fatalf("expected distinct non-empty stateless SSE keys, got k1=%q k2=%q", k1, k2)
	}
	// Restricting k1 to dev0://sites must NOT suppress dev0://services for k2.
	if err := h.ensureResSubs().Subscribe(k1, "dev0://sites"); err != nil {
		t.Fatal(err)
	}
	a.NotifyMCPResourcesUpdated("dev0://services")
	select {
	case <-ch1:
		t.Fatal("k1 should not receive unsubscribed dev0://services")
	default:
	}
	select {
	case note := <-ch2:
		if !strings.Contains(string(note.Params), "dev0://services") {
			t.Fatalf("unexpected note for k2: %+v", note)
		}
	default:
		t.Fatal("expected k2 to receive dev0://services independently of k1")
	}
	cancel1()
	cancel2()
	if h.ensureResSubs().SessionCount() != 0 {
		t.Fatalf("expected stateless tracker entries cleaned up on cancel, got %d", h.ensureResSubs().SessionCount())
	}
}
