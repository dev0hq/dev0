package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIPCv8NegotiationAndConnVersionLock(t *testing.T) {
	if ProtocolVersion != 11 || MinProtocolVersion != 10 {
		t.Fatalf("unexpected IPC v11 constants: ProtocolVersion=%d MinProtocolVersion=%d", ProtocolVersion, MinProtocolVersion)
	}
	for _, old := range []int{9, 8, 7, 6, 5, 4} {
		_, err := NegotiateProtocolVersion(old)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via dev0 v11.x") {
			t.Fatalf("expected upgrade-via-v11.x error for v%d, got %v", old, err)
		}
	}
	if _, err := NegotiateConnVersion(11, 10); err == nil {
		t.Fatal("expected mid-connection version downgrade v11->v10 rejected")
	}
	if _, err := NegotiateConnVersion(10, 11); err == nil {
		t.Fatal("expected mid-connection version mismatch v10->v11 rejected")
	}
	if v, err := NegotiateConnVersion(0, 10); err != nil || v != 10 {
		t.Fatalf("expected initial negotiate 0->10, got v=%d err=%v", v, err)
	}

	ep := testEndpoint(t, "v8connlock")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "11.0.0-test", Endpoint: ep})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	conn, err := Dial(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	// Lock connection to v10 via hello.
	hello := Frame{
		Version: 10,
		Type:    FrameTypeRequest,
		ID:      "h1",
		Method:  "hello",
		Params:  json.RawMessage(`{"clientProtocol":10}`),
	}
	if err := EncodeFrame(conn, hello); err != nil {
		t.Fatal(err)
	}
	hResp, err := DecodeFrame(conn)
	if err != nil || hResp.Version != 10 || hResp.Error != nil {
		t.Fatalf("unexpected v10 hello resp: %+v err=%v", hResp, err)
	}

	// Sending a v11 frame on a v10-locked connection must return BAD_VERSION.
	mismatch := Frame{Version: 11, Type: FrameTypeRequest, ID: "p1", Method: "ping"}
	if err := EncodeFrame(conn, mismatch); err != nil {
		t.Fatal(err)
	}
	mResp, err := DecodeFrame(conn)
	if err != nil || mResp.Error == nil || mResp.Error.Code != ErrCodeBadVersion {
		t.Fatalf("expected BAD_VERSION on mid-connection version switch, got %+v err=%v", mResp, err)
	}
}

func TestIPCv8StreamFlowControlCreditsAndGuaranteedEOF(t *testing.T) {
	ep := testEndpoint(t, "v8credits")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "9.0.0-test", Endpoint: ep})
	var sentCount atomic.Int32
	if err := srv.RegisterStream("credit.stream", func(ctx context.Context, _ json.RawMessage, send func(any, bool) error) error {
		for i := 1; i <= 5; i++ {
			if err := send(map[string]int{"i": i}, false); err != nil {
				return err
			}
			sentCount.Add(1)
		}
		return send(nil, true)
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.RegisterStream("hang.stream", func(ctx context.Context, _ json.RawMessage, _ func(any, bool) error) error {
		<-ctx.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, time.Second)
	mc, err := client.DialMux(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mc.Close() }()

	// Open with 2 initial credits; server must pause after sending 2 chunks.
	st, err := mc.OpenStreamWithCredits(ctx, "credit.stream", nil, 2)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, ok := <-st.Chunks(); !ok {
			t.Fatal("stream closed before receiving initial 2 chunks")
		}
	}
	time.Sleep(60 * time.Millisecond)
	if got := sentCount.Load(); got != 2 {
		t.Fatalf("expected producer paused at 2 chunks due to credits, got %d", got)
	}
	// Grant 3 more credits; remaining 3 chunks + EOF must arrive cleanly.
	if _, err := st.GrantCredits(ctx, 3); err != nil {
		t.Fatalf("GrantCredits: %v", err)
	}
	gotRest := 0
	sawEOF := false
	for fr := range st.Chunks() {
		if fr.EOF {
			sawEOF = true
			continue
		}
		gotRest++
	}
	if gotRest != 3 || !sawEOF {
		t.Fatalf("expected 3 remaining chunks + EOF, got rest=%d sawEOF=%v", gotRest, sawEOF)
	}

	// Guaranteed EOF on explicit stream.close over raw connection.
	conn, err := Dial(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	openReq, _ := NewRequest("op1", "stream.open", map[string]any{"streamId": "st-eof", "method": "hang.stream"})
	if err := EncodeFrame(conn, openReq); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeFrame(conn); err != nil {
		t.Fatal(err)
	}
	closeReq, _ := NewRequest("cl1", "stream.close", map[string]string{"streamId": "st-eof"})
	if err := EncodeFrame(conn, closeReq); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	eofSeen := false
	for range 4 {
		fr, err := DecodeFrame(conn)
		if err != nil {
			t.Fatalf("waiting for guaranteed EOF failed: %v", err)
		}
		if fr.Type == FrameTypeStream && fr.StreamID == "st-eof" && fr.EOF {
			eofSeen = true
			break
		}
	}
	if !eofSeen {
		t.Fatal("expected guaranteed EOF stream frame after stream.close")
	}
}

func TestDBPoolBrokerV3SharedDataPlane(t *testing.T) {
	broker := NewDBPoolBroker()
	dp := NewDataPlaneBroker(broker, false)
	var canceled []string
	dp.SetOnCancelStream(func(id string) { canceled = append(canceled, id) })

	if err := broker.Upsert(PoolEntry{ID: "sql-1", ConnID: "c1", Driver: "postgres", Label: "Main PG"}); err != nil {
		t.Fatal(err)
	}
	if err := broker.Upsert(PoolEntry{ID: "redis-1", ConnID: "r1", Driver: "redis", Label: "Local Redis"}); err != nil {
		t.Fatal(err)
	}
	// Disabled ownDataPlane fails closed for attach & stream registration.
	if _, err := dp.AttachConsumer("sql-1", "win-1"); !errors.Is(err, ErrDataPlaneNotOwned) {
		t.Fatalf("expected ErrDataPlaneNotOwned when disabled, got %v", err)
	}
	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "mon-1", PoolID: "redis-1", Kind: DataPlaneStreamMonitor}); !errors.Is(err, ErrDataPlaneNotOwned) {
		t.Fatalf("expected ErrDataPlaneNotOwned on RegisterStream when disabled, got %v", err)
	}

	// Enable live via SetOwned.
	dp.SetOwned(true)
	if _, err := dp.AttachConsumer("sql-1", "win-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.AttachConsumer("sql-1", "cli-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.AttachConsumer("sql-1", "mcp-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.PinTx("sql-1", "tx-live"); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "mon-1", PoolID: "redis-1", ConnID: "r1", Kind: DataPlaneStreamMonitor, ConsumerID: "win-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "ps-1", PoolID: "redis-1", ConnID: "r1", Kind: DataPlaneStreamPubSub, ConsumerID: "mcp-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "q-1", PoolID: "sql-1", ConnID: "c1", Kind: DataPlaneStreamSQL, ConsumerID: "win-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := dp.HeartbeatStream("mon-1", 5, 1024); err != nil {
		t.Fatal(err)
	}

	// GUI restart simulation: detaching win-1 cancels only win-1 streams while pools & pinned tx survive.
	reaped := dp.DetachConsumerEverywhere("win-1")
	if reaped != 2 {
		t.Fatalf("expected 2 win-1 streams cancelled, got %d", reaped)
	}
	if len(canceled) != 2 {
		t.Fatalf("expected onCancelStream called twice, got %v", canceled)
	}
	st := dp.Status()
	if !st.Owned || st.ActivePools != 2 || st.PinnedTxCount != 1 || st.ActiveStreams != 1 || st.StreamsByKind[DataPlaneStreamPubSub] != 1 {
		t.Fatalf("unexpected data plane status after GUI detach: %+v", st)
	}
	pools := dp.ListPools()
	if pools[0].ID != "redis-1" || pools[0].EngineKind != "redis" || !slices.Equal(pools[1].Consumers, []string{"cli-1", "mcp-1"}) {
		t.Fatalf("unexpected shared pool view: %+v", pools)
	}

	// Verify IPC v8 RPC handlers.
	ep := testEndpoint(t, "v8dp")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "9.0.0-test", Endpoint: ep})
	if err := RegisterIPCv8Handlers(srv, IPCv8Deps{DataPlane: dp, Broker: broker}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, time.Second)
	var rpcStatus DataPlaneStatus
	if err := client.Call(ctx, "dataplane.status", nil, &rpcStatus); err != nil || !rpcStatus.Owned || rpcStatus.ActivePools != 2 {
		t.Fatalf("dataplane.status got=%+v err=%v", rpcStatus, err)
	}
	hello, err := client.Hello(ctx, HelloParams{ClientProtocol: 10, RequestedCapabilities: []string{"ipc.v10", "streams.credits", "dataplane.v3"}})
	if err != nil || len(hello.MatchedCapabilities) != 3 {
		t.Fatalf("expected v10 capabilities matched, got %+v err=%v", hello, err)
	}
}

func TestPTYMuxBackgroundReaperEnforcesTTL(t *testing.T) {
	backend := newFakePTYBackend()
	mux := NewPTYMux(backend, nil)
	mux.SetExitedTTL(35 * time.Millisecond)
	mux.StartReaper(20 * time.Millisecond)
	defer mux.CloseAll()

	if _, err := mux.Create(PTYCreateParams{ID: "reap-me", Shell: "bash"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mux.Attach(PTYAttachParams{ID: "reap-me", ClientID: "ghost"}); err != nil {
		t.Fatal(err)
	}
	backend.Close("reap-me")

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		mux.mu.Lock()
		_, exists := mux.sessions["reap-me"]
		mux.mu.Unlock()
		if !exists {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("expected background reaper to evict exited PTY session after TTL without RPC polling")
}

func TestMCPHubV4StreamableHTTPSessionsAndExpiry(t *testing.T) {
	ep := testEndpoint(t, "mcphubv4")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "9.0.0-test", Endpoint: ep})
	backend := &stubMCPBackend{}
	hub := NewMCPHubV3(MCPHubV3Config{
		Owned:           true,
		Mode:            MCPModeInteractiveWrite,
		Backend:         backend,
		IPCServer:       srv,
		ApprovalTimeout: 500 * time.Millisecond,
	})
	if err := RegisterIPCv8Handlers(srv, IPCv8Deps{MCP: hub}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	st, token, err := hub.Start(MCPModeInteractiveWrite, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hub.Stop() }()

	// 1. Initialize negotiates 2025-03-26 and issues Mcp-Session-Id.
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

	// 2. Origin defense rejects non-loopback Origin.
	badOriginReq, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	badOriginReq.Header.Set("Authorization", "Bearer "+token)
	badOriginReq.Header.Set("Origin", "https://evil.example")
	badOriginResp, err := http.DefaultClient.Do(badOriginReq)
	if err != nil || badOriginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Origin, got %v err=%v", badOriginResp, err)
	}
	_ = badOriginResp.Body.Close()

	// 3. SSE streaming response mode on POST /mcp when Accept: text/event-stream.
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

	// 4. GET /mcp opens session SSE stream and receives live tools/list_changed broadcast.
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
	if n, err := hub.Notify(MCPNotifyToolsListChanged, nil); err != nil || n != 1 {
		t.Fatalf("Notify failed: n=%d err=%v", n, err)
	}
	sc := bufio.NewScanner(getResp.Body)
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
		t.Fatalf("expected event: message + id + tools/list_changed on GET /mcp, got %q", joined)
	}

	// 5. DELETE /mcp terminates session; subsequent requests with old ID return 404.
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

	// 6. Expired approval request MUST fail closed even if Resolve(true) arrives before timer cleanup.
	relay := NewMCPApprovalRelay(nil, nil)
	if _, err := relay.RegisterApprover("win-1"); err != nil {
		t.Fatal(err)
	}
	item := &pendingMCPApproval{
		req: MCPApprovalRequest{
			ID:        "exp-1",
			Tool:      "do_write",
			ExpiresAt: time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano),
		},
		decision: make(chan bool, 1),
	}
	relay.mu.Lock()
	relay.pending["exp-1"] = item
	relay.order = append(relay.order, "exp-1")
	relay.mu.Unlock()
	if err := relay.Resolve("exp-1", true); err == nil || !strings.Contains(strings.ToLower(err.Error()), "expired") {
		t.Fatalf("expected expired approval rejected, got %v", err)
	}
	if approved := <-item.decision; approved {
		t.Fatal("expected expired approval decision to be false")
	}

	// Verify unused import guard for bytes.
	_ = bytes.Buffer{}
}
