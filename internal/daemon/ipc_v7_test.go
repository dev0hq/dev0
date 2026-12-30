package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeMCPDaemonHandler struct {
	approvers map[string]struct{}
	lastNote  string
	subs      int
}

func (f *fakeMCPDaemonHandler) Status() MCPDaemonStatus {
	return MCPDaemonStatus{
		Owned:             true,
		Running:           true,
		URL:               "http://127.0.0.1:0/mcp",
		Mode:              "interactive-write",
		ApproverConnected: len(f.approvers) > 0,
		ApproverCount:     len(f.approvers),
	}
}

func (f *fakeMCPDaemonHandler) RegisterApprover(windowID string) (int, error) {
	if f.approvers == nil {
		f.approvers = make(map[string]struct{})
	}
	f.approvers[windowID] = struct{}{}
	return len(f.approvers), nil
}

func (f *fakeMCPDaemonHandler) UnregisterApprover(windowID string) int {
	delete(f.approvers, windowID)
	return len(f.approvers)
}

func (f *fakeMCPDaemonHandler) Notify(method string, _ json.RawMessage) (int, error) {
	f.lastNote = method
	return f.subs, nil
}

func TestIPCv7NegotiationRetiresV5(t *testing.T) {
	if ProtocolVersion != 11 || MinProtocolVersion != 10 {
		t.Fatalf("unexpected protocol constants: ProtocolVersion=%d MinProtocolVersion=%d", ProtocolVersion, MinProtocolVersion)
	}
	if v, err := NegotiateProtocolVersion(0); err != nil || v != 11 {
		t.Fatalf("expected 0->11, got v=%d err=%v", v, err)
	}
	if v, err := NegotiateProtocolVersion(11); err != nil || v != 11 {
		t.Fatalf("expected 11->11, got v=%d err=%v", v, err)
	}
	if v, err := NegotiateProtocolVersion(10); err != nil || v != 10 {
		t.Fatalf("expected 10->10, got v=%d err=%v", v, err)
	}
	for _, old := range []int{9, 8, 7, 6, 5, 4, 3} {
		_, err := NegotiateProtocolVersion(old)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "upgrade via dev0 v11.x") {
			t.Fatalf("expected explicit upgrade-via-v11.x error for v%d, got %v", old, err)
		}
	}
	if _, err := NegotiateProtocolVersion(12); err == nil {
		t.Fatal("expected error for future protocol version 12")
	}
}

func TestWindowSyncHubV3LeaseHeartbeatExpiryAndStrictPush(t *testing.T) {
	hub := NewWindowSyncHub()
	lock, err := hub.AcquireConnectionLockWithLease(ConnectionLockEntry{
		ConnID:   "db-prod",
		Kind:     "db",
		WindowID: "win-1",
	}, 10*time.Second)
	if err != nil {
		t.Fatalf("AcquireConnectionLockWithLease: %v", err)
	}
	if lock.ExpiresAt == "" || lock.LeaseTTLSeconds != 10 {
		t.Fatalf("expected lease metadata populated, got %+v", lock)
	}

	// Heartbeat extends the lease for the owner and rejects non-owners.
	hb, err := hub.HeartbeatConnectionLock("db-prod", "win-1", 20*time.Second)
	if err != nil || hb.LeaseTTLSeconds != 20 {
		t.Fatalf("HeartbeatConnectionLock owner got=%+v err=%v", hb, err)
	}
	if _, err := hub.HeartbeatConnectionLock("db-prod", "win-2", 20*time.Second); !errors.Is(err, ErrWindowLockNotFound) {
		t.Fatalf("expected ErrWindowLockNotFound for non-owner heartbeat, got %v", err)
	}

	// Force expiry in the past and verify pruning + automatic reclaim by another window.
	expiredAt := time.Now().UTC().Add(-time.Second).Format(time.RFC3339Nano)
	locks := []ConnectionLockEntry{{
		ConnID:          "db-prod",
		Kind:            "db",
		WindowID:        "win-1",
		ExpiresAt:       expiredAt,
		LeaseTTLSeconds: 5,
	}}
	if _, err := hub.SetState(WindowStatePatch{ConnectionLocks: &locks}); err != nil {
		t.Fatalf("SetState expired lock: %v", err)
	}
	if live := hub.ListConnectionLocks(time.Now().UTC()); len(live) != 0 {
		t.Fatalf("expected expired lock pruned, got %+v", live)
	}
	if _, err := hub.AcquireConnectionLockWithLease(ConnectionLockEntry{
		ConnID:   "db-prod",
		Kind:     "db",
		WindowID: "win-2",
	}, 10*time.Second); err != nil {
		t.Fatalf("expected win-2 to reclaim expired lock, got %v", err)
	}

	// Strict push propagates slow-client drops explicitly (zero silent drops).
	srv := NewServer(ServerConfig{Version: "8.0.0-test", SubscriberBuffer: 1})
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
	// Pre-fill subscriber buffer so PublishStrict must report ErrCodeSlowClient.
	sub.ch <- Frame{Version: ProtocolVersion, Type: FrameTypeEvent, Event: "window.state", Seq: 1}
	ws := "C:/app"
	_, _, pushErr := hub.PushState(srv, WindowStatePatch{ActiveWorkspace: &ws})
	if pushErr == nil || !strings.Contains(pushErr.Error(), ErrCodeSlowClient) {
		t.Fatalf("expected explicit SLOW_CLIENT error from PushState, got %v", pushErr)
	}
}

func TestDBPoolBrokerV2PinProtectEvictAndTelemetry(t *testing.T) {
	broker := NewDBPoolBroker()
	var evicted []string
	broker.SetOnEvict(func(poolID string) { evicted = append(evicted, poolID) })

	if err := broker.Upsert(PoolEntry{ID: "pool-tx", ConnID: "c1", Driver: "postgres", Label: "Primary", HandleID: "h-1", ActiveConns: 1, TotalQueries: 5}); err != nil {
		t.Fatal(err)
	}
	pinned, err := broker.PinTx("pool-tx", "tx-1")
	if err != nil || pinned.PinnedTxCount != 1 || pinned.State != "pinned" {
		t.Fatalf("PinTx got=%+v err=%v", pinned, err)
	}
	if ids := broker.ListPinnedTx("pool-tx"); !slices.Equal(ids, []string{"tx-1"}) {
		t.Fatalf("ListPinnedTx got=%v", ids)
	}

	// Telemetry refresh must preserve pinned transaction state.
	tel, err := broker.RecordTelemetry("pool-tx", 7, 2, 1, 4096)
	if err != nil || tel.TotalQueries != 12 || tel.PinnedTxCount != 1 || tel.State != "pinned" || tel.MemoryBytes != 4096 {
		t.Fatalf("RecordTelemetry got=%+v err=%v", tel, err)
	}

	// Silent eviction must refuse pinned pools.
	if broker.Evict("pool-tx") {
		t.Fatal("expected non-forced Evict to protect pinned pool")
	}
	if ok, err := broker.EvictV2("pool-tx", false); ok || !errors.Is(err, ErrPoolPinned) {
		t.Fatalf("expected ErrPoolPinned on EvictV2(force=false), got ok=%v err=%v", ok, err)
	}

	// Unpinning allows clean eviction.
	unpinned, err := broker.UnpinTx("pool-tx", "tx-1")
	if err != nil || unpinned.PinnedTxCount != 0 || unpinned.State != "active" {
		t.Fatalf("UnpinTx got=%+v err=%v", unpinned, err)
	}
	if ok, err := broker.EvictV2("pool-tx", false); err != nil || !ok {
		t.Fatalf("expected EvictV2 after unpin to succeed, got ok=%v err=%v", ok, err)
	}
	if !slices.Equal(evicted, []string{"pool-tx"}) {
		t.Fatalf("expected onEvict called once for pool-tx, got %v", evicted)
	}

	// Forced eviction removes even a pinned pool.
	_ = broker.Upsert(PoolEntry{ID: "pool-force", ConnID: "c2", Driver: "mysql", Label: "Force"})
	if _, err := broker.PinTx("pool-force", "tx-9"); err != nil {
		t.Fatal(err)
	}
	if ok, err := broker.EvictV2("pool-force", true); err != nil || !ok {
		t.Fatalf("expected forced EvictV2 to succeed, got ok=%v err=%v", ok, err)
	}
}

func TestIPCv7HandlersPTYOverlayEnvAndStream(t *testing.T) {
	ep := testEndpoint(t, "v7all")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "8.0.0-test", Endpoint: ep})
	hub := NewWindowSyncHub()
	broker := NewDBPoolBroker()
	mcp := &fakeMCPDaemonHandler{subs: 2}
	ptyBackend := newFakePTYBackend()
	mux := NewPTYMux(ptyBackend, srv)

	if err := RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatal(err)
	}
	if err := RegisterPoolBrokerUpsertHandler(srv, broker); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWindowLockHandlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	if err := RegisterIPCv7Handlers(srv, IPCv7Deps{Hub: hub, Broker: broker, MCP: mcp}); err != nil {
		t.Fatal(err)
	}
	if err := RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, DefaultDialTimeout)
	hello, err := client.Hello(ctx, HelloParams{
		ClientProtocol:        10,
		RequestedCapabilities: []string{"window.sync.v3", "db.pool.v2", "mcp.hub.v3", "pty"},
	})
	if err != nil || len(hello.MatchedCapabilities) != 4 {
		t.Fatalf("unexpected v7 hello: %+v err=%v", hello, err)
	}

	// MCP v7 RPCs.
	var reg map[string]any
	if err := client.Call(ctx, "mcp.approver.register", map[string]string{"windowId": "main"}, &reg); err != nil || reg["approverConnected"] != true {
		t.Fatalf("mcp.approver.register got=%+v err=%v", reg, err)
	}
	var note map[string]any
	if err := client.Call(ctx, "mcp.notify", map[string]any{"method": "notifications/tools/list_changed"}, &note); err != nil || mcp.lastNote != "notifications/tools/list_changed" {
		t.Fatalf("mcp.notify got=%+v lastNote=%q err=%v", note, mcp.lastNote, err)
	}
	if err := client.Call(ctx, "mcp.notify", map[string]any{"method": "notifications/invalid"}, nil); err == nil {
		t.Fatal("expected unsupported mcp notification rejected")
	}

	// PTY overlay & env sanitization + StreamPTY.
	cleanEnv := sanitizePTYEnv([]string{"DEV0_OVERLAY=staging", "LD_PRELOAD=/evil.so", "BAD=a\nb", "OK=1"})
	if !slices.Equal(cleanEnv, []string{"DEV0_OVERLAY=staging", "OK=1"}) {
		t.Fatalf("sanitizePTYEnv failed: %v", cleanEnv)
	}
	info, err := client.CreatePTY(ctx, PTYCreateParams{
		ID:       "tab-1",
		Shell:    "bash",
		Overlay:  "staging",
		SafeMode: true,
		Env:      cleanEnv,
	})
	if err != nil || info.Overlay != "staging" || !info.SafeMode {
		t.Fatalf("CreatePTY overlay metadata mismatch: %+v err=%v", info, err)
	}
	ptyBackend.emit("tab-1", []byte("ready>"))
	mc, ms, err := client.StreamPTY(ctx, PTYAttachParams{ID: "tab-1"})
	if err != nil {
		t.Fatalf("StreamPTY: %v", err)
	}
	defer func() {
		ms.Close()
		_ = mc.Close()
	}()
	select {
	case fr := <-ms.Chunks():
		var ev PTYDataEvent
		if err := json.Unmarshal(fr.Params, &ev); err != nil {
			t.Fatalf("decode pty stream frame: %v", err)
		}
		raw, _ := base64.StdEncoding.DecodeString(ev.DataBase64)
		if string(raw) != "ready>" {
			t.Fatalf("expected 'ready>' on pty.stream, got %q", string(raw))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pty.stream scrollback chunk")
	}
}
