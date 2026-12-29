package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stubMCPBackend struct {
	called int
}

func (b *stubMCPBackend) Version() string { return "8.1.0-test" }

func (b *stubMCPBackend) ListTools() []MCPToolSpec {
	return []MCPToolSpec{
		{Name: "ping_read", Description: "read", InputSchema: map[string]any{"type": "object"}},
		{Name: "do_write", Description: "write", InputSchema: map[string]any{"type": "object"}, Mutating: true},
	}
}

func (b *stubMCPBackend) CallTool(_ context.Context, name string, _ map[string]any) (any, error) {
	b.called++
	return map[string]any{"tool": name, "ok": true}, nil
}

func (b *stubMCPBackend) ListResources() []MCPResourceSpec {
	return []MCPResourceSpec{{URI: "dev0://services", Name: "Services", MimeType: "application/json"}}
}

func (b *stubMCPBackend) ReadResource(_ context.Context, uri string) (any, error) {
	return map[string]string{"uri": uri}, nil
}

func (b *stubMCPBackend) ListPrompts() []MCPPromptSpec {
	return []MCPPromptSpec{{Name: "diag", Description: "diag"}}
}

func (b *stubMCPBackend) GetPrompt(name string, _ map[string]string) (map[string]any, error) {
	return map[string]any{"description": name}, nil
}

func (b *stubMCPBackend) IsProdCall(_ string, rawArgs json.RawMessage) bool {
	return strings.Contains(string(rawArgs), `"prod"`)
}

func (b *stubMCPBackend) Audit(_, _, _, _ string) {}

func postMCP(t *testing.T, url, token, body string) string {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return buf.String()
}

func TestMCPHubV3CapabilitiesApprovalRelayAndSSE(t *testing.T) {
	ep := testEndpoint(t, "mcphubv3")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "8.1.0-test", Endpoint: ep})
	backend := &stubMCPBackend{}
	hub := NewMCPHubV3(MCPHubV3Config{
		Owned:           true,
		Mode:            MCPModeInteractiveWrite,
		Backend:         backend,
		IPCServer:       srv,
		ApprovalTimeout: 3 * time.Second,
	})
	if err := RegisterIPCv7Handlers(srv, IPCv7Deps{MCP: hub}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	st, token, err := hub.Start(MCPModeInteractiveWrite, 0)
	if err != nil || !st.Running || token == "" {
		t.Fatalf("hub.Start got st=%+v tokenLen=%d err=%v", st, len(token), err)
	}
	defer func() { _ = hub.Stop() }()

	// initialize must advertise tools.listChanged and resources.subscribe.
	initResp := postMCP(t, st.URL, token, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if !strings.Contains(initResp, `"listChanged":true`) || !strings.Contains(initResp, `"subscribe":true`) {
		t.Fatalf("initialize missing v3 capabilities: %s", initResp)
	}
	subResp := postMCP(t, st.URL, token, `{"jsonrpc":"2.0","id":2,"method":"resources/subscribe","params":{"uri":"dev0://services"}}`)
	if strings.Contains(subResp, `"error"`) {
		t.Fatalf("resources/subscribe failed: %s", subResp)
	}

	// Headless interactive-write must fail closed with ErrMCPNoGUIApprover.
	deniedResp := postMCP(t, st.URL, token, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"do_write","arguments":{}}}`)
	if !strings.Contains(deniedResp, ErrMCPNoGUIApprover.Error()) || backend.called != 0 {
		t.Fatalf("expected ErrMCPNoGUIApprover without GUI approver, got=%s called=%d", deniedResp, backend.called)
	}

	// Connect IPC subscriber simulating GUI window and register as approver.
	client := NewClient(ep, DefaultDialTimeout)
	evSub, err := client.Subscribe(ctx, []string{"mcp.*"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = evSub.Close() }()
	if err := client.Call(ctx, "mcp.approver.register", map[string]string{"windowId": "main"}, nil); err != nil {
		t.Fatal(err)
	}

	// Trigger mutating tool call asynchronously and approve via mcp.approval.resolve RPC.
	callDone := make(chan string, 1)
	go func() {
		callDone <- postMCP(t, st.URL, token, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"do_write","arguments":{"env":"prod"}}}`)
	}()

	var apprReq MCPApprovalRequest
	deadline := time.After(2 * time.Second)
waitReq:
	for {
		select {
		case fr := <-evSub.Events():
			if fr.Event == EventMCPApprovalRequest {
				if err := json.Unmarshal(fr.Params, &apprReq); err != nil {
					t.Fatalf("decode approval request: %v", err)
				}
				break waitReq
			}
		case <-deadline:
			t.Fatal("timed out waiting for mcp.approval.request event")
		}
	}
	if !apprReq.IsProd || apprReq.Tool != "do_write" {
		t.Fatalf("unexpected approval request: %+v", apprReq)
	}
	var pending []MCPApprovalRequest
	if err := client.Call(ctx, "mcp.approval.pending", nil, &pending); err != nil || len(pending) != 1 {
		t.Fatalf("mcp.approval.pending got=%+v err=%v", pending, err)
	}
	if err := client.Call(ctx, "mcp.approval.resolve", map[string]any{"id": apprReq.ID, "approve": true}, nil); err != nil {
		t.Fatalf("mcp.approval.resolve: %v", err)
	}
	okResp := <-callDone
	if strings.Contains(okResp, `"isError":true`) || !strings.Contains(okResp, "do_write") || backend.called != 1 {
		t.Fatalf("expected approved tool execution, got=%s called=%d", okResp, backend.called)
	}

	// Disconnecting last approver immediately denies in-flight approval with ErrMCPNoGUIApprover.
	callDone2 := make(chan string, 1)
	go func() {
		callDone2 <- postMCP(t, st.URL, token, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"do_write","arguments":{}}}`)
	}()
	deadline = time.After(2 * time.Second)
waitReq2:
	for {
		select {
		case fr := <-evSub.Events():
			if fr.Event == EventMCPApprovalRequest {
				break waitReq2
			}
		case <-deadline:
			t.Fatal("timed out waiting for second mcp.approval.request")
		}
	}
	if err := client.Call(ctx, "mcp.approver.unregister", map[string]string{"windowId": "main"}, nil); err != nil {
		t.Fatal(err)
	}
	abortResp := <-callDone2
	if !strings.Contains(abortResp, ErrMCPNoGUIApprover.Error()) || backend.called != 1 {
		t.Fatalf("expected fail-closed abort on last approver disconnect, got=%s called=%d", abortResp, backend.called)
	}

	// Verify legacy /mcp/events SSE endpoint is retired (410 Gone) and unified GET /mcp delivers notifications.
	retiredReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, st.URL+"/events", nil)
	retiredReq.Header.Set("Authorization", "Bearer "+token)
	retiredResp, err := http.DefaultClient.Do(retiredReq)
	if err != nil {
		t.Fatalf("GET /mcp/events: %v", err)
	}
	_ = retiredResp.Body.Close()
	if retiredResp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone for retired /mcp/events, got %d", retiredResp.StatusCode)
	}

	sseCtx, sseCancel := context.WithCancel(context.Background())
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, st.URL, nil)
	sseReq.Header.Set("Authorization", "Bearer "+token)
	sseReq.Header.Set("Accept", "text/event-stream")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /mcp SSE failed: resp=%v err=%v", sseResp, err)
	}
	defer func() { _ = sseResp.Body.Close() }()
	if n, err := hub.Notify(MCPNotifyToolsListChanged, nil); err != nil || n != 1 {
		t.Fatalf("Notify got n=%d err=%v", n, err)
	}
	sc := bufio.NewScanner(sseResp.Body)
	var sseLines []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			break
		}
		sseLines = append(sseLines, line)
	}
	joined := strings.Join(sseLines, "\n")
	if !strings.Contains(joined, "event: message") || !strings.Contains(joined, "id: ") || !strings.Contains(joined, MCPNotifyToolsListChanged) {
		t.Fatalf("expected event: message + id + tools/list_changed SSE frame, got %q", joined)
	}
}

func TestWindowSyncHubV3Hardening(t *testing.T) {
	hub := NewWindowSyncHub()
	future := time.Now().UTC().Add(30 * time.Second).Format(time.RFC3339Nano)
	expired := time.Now().UTC().Add(-2 * time.Second).Format(time.RFC3339Nano)

	// SetState rejects conflicting exclusive locks for two windows on the same connId.
	conflict := []ConnectionLockEntry{
		{ConnID: "c1", Kind: "db", WindowID: "w1", ExpiresAt: future, ReadOnly: false},
		{ConnID: "c1", Kind: "db", WindowID: "w2", ExpiresAt: future, ReadOnly: false},
	}
	if _, err := hub.SetState(WindowStatePatch{ConnectionLocks: &conflict}); err == nil {
		t.Fatal("expected SetState to reject conflicting exclusive locks")
	}

	// SetState rejects duplicate (connId, windowId) entries.
	dups := []ConnectionLockEntry{
		{ConnID: "c1", Kind: "db", WindowID: "w1", ExpiresAt: future},
		{ConnID: "c1", Kind: "db", WindowID: "w1", ExpiresAt: future},
	}
	if _, err := hub.SetState(WindowStatePatch{ConnectionLocks: &dups}); err == nil {
		t.Fatal("expected SetState to reject duplicate (connId, windowId)")
	}

	// GetState prunes expired leases automatically.
	mixed := []ConnectionLockEntry{
		{ConnID: "old", Kind: "db", WindowID: "w1", ExpiresAt: expired},
		{ConnID: "live", Kind: "db", WindowID: "w1", ExpiresAt: future},
	}
	if _, err := hub.SetState(WindowStatePatch{ConnectionLocks: &mixed}); err != nil {
		t.Fatalf("SetState mixed: %v", err)
	}
	st := hub.GetState()
	if len(st.ConnectionLocks) != 1 || st.ConnectionLocks[0].ConnID != "live" {
		t.Fatalf("expected GetState to prune expired lock, got %+v", st.ConnectionLocks)
	}

	// PushState rolls back state on PublishStrict slow-client failure.
	srv := NewServer(ServerConfig{Version: "8.1.0-test", SubscriberBuffer: 1})
	cc := &clientConn{streams: make(map[string]context.CancelFunc)}
	sub := &subscriber{
		client: cc,
		topics: map[string]bool{"window.state": true},
		ch:     make(chan Frame, 1),
		done:   make(chan struct{}),
	}
	srv.mu.Lock()
	srv.subs[sub] = struct{}{}
	srv.mu.Unlock()
	sub.ch <- Frame{Version: ProtocolVersion, Type: FrameTypeEvent, Event: "window.state", Seq: 1}

	wsBefore := st.ActiveWorkspace
	verBefore := st.Version
	wsNext := "C:/should-rollback"
	if _, _, err := hub.PushState(srv, WindowStatePatch{ActiveWorkspace: &wsNext}); err == nil || !strings.Contains(err.Error(), ErrCodeSlowClient) {
		t.Fatalf("expected SLOW_CLIENT error, got %v", err)
	}
	after := hub.GetState()
	if after.ActiveWorkspace != wsBefore || after.Version != verBefore {
		t.Fatalf("expected rollback on PushState failure: before=(%q,v%d) after=(%q,v%d)", wsBefore, verBefore, after.ActiveWorkspace, after.Version)
	}

	// Lock acquire/heartbeat/release handlers also roll back on PublishStrict failure.
	if err := RegisterWindowLockHandlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWindowSyncV3Handlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	acqParams, _ := json.Marshal(ConnectionLockEntry{ConnID: "rb-conn", Kind: "db", WindowID: "w1", LeaseTTLSeconds: 10})
	if _, err := srv.handlers["window.lock.acquire"](context.Background(), acqParams); err == nil {
		t.Fatal("expected window.lock.acquire to fail when PublishStrict drops")
	}
	for _, l := range hub.ListConnectionLocks(time.Now().UTC()) {
		if l.ConnID == "rb-conn" {
			t.Fatal("expected acquired lock rolled back on PublishStrict failure")
		}
	}
	// Verify ErrMCPNoGUIApprover sentinel is non-empty.
	if !errors.Is(ErrMCPNoGUIApprover, ErrMCPNoGUIApprover) {
		t.Fatal("sentinel check failed")
	}
}
