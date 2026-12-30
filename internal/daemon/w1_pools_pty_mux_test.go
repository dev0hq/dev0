package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDBPoolBrokerLRUEvictionInvokesCallbackOutsideLock(t *testing.T) {
	broker := NewDBPoolBroker()
	var (
		mu      sync.Mutex
		evicted []string
	)
	broker.SetOnEvict(func(poolID string) {
		// Re-entering broker read methods inside onEvict proves the callback runs unlocked.
		_ = broker.Stats()
		_ = broker.List()
		mu.Lock()
		evicted = append(evicted, poolID)
		mu.Unlock()
	})

	base := time.Now().UTC().Add(-time.Hour)
	for i := range maxTrackedPools {
		id := fmt.Sprintf("pool-%03d", i)
		if err := broker.Upsert(PoolEntry{
			ID:         id,
			ConnID:     id,
			Driver:     "sqlite",
			Label:      id,
			LastUsedAt: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("Upsert %s: %v", id, err)
		}
	}
	// Pin the oldest pool so LRU skips it and evicts pool-001 instead.
	if _, err := broker.PinTx("pool-000", "tx-keep"); err != nil {
		t.Fatalf("PinTx pool-000: %v", err)
	}
	if err := broker.Upsert(PoolEntry{
		ID:         "pool-new",
		ConnID:     "pool-new",
		Driver:     "sqlite",
		Label:      "new",
		LastUsedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Upsert pool-new: %v", err)
	}

	mu.Lock()
	got := append([]string(nil), evicted...)
	mu.Unlock()
	if len(got) != 1 || got[0] != "pool-001" {
		t.Fatalf("expected onEvict([pool-001]), got %v", got)
	}
	if pins := broker.ListPinnedTx("pool-000"); len(pins) != 1 {
		t.Fatalf("expected pool-000 pin preserved, got %v", pins)
	}
}

func TestPTYMuxMultiClientDetachAndAutoPruneExited(t *testing.T) {
	backend := newFakePTYBackend()
	mux := NewPTYMux(backend, nil)
	mux.SetExitedTTL(40 * time.Millisecond)
	t.Cleanup(mux.CloseAll)

	// 1. Multi-client detach removes only the specified ClientID.
	if _, err := mux.Create(PTYCreateParams{ID: "shared", Shell: "bash"}); err != nil {
		t.Fatal(err)
	}
	a1, err := mux.Attach(PTYAttachParams{ID: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	a2, err := mux.Attach(PTYAttachParams{ID: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if a1.ClientID == "" || a2.ClientID == "" || a1.ClientID == a2.ClientID {
		t.Fatalf("expected distinct generated clientIDs, got %q and %q", a1.ClientID, a2.ClientID)
	}
	det, err := mux.Detach(PTYAttachParams{ID: "shared", ClientID: a1.ClientID})
	if err != nil || det.AttachedCount != 1 {
		t.Fatalf("expected AttachedCount=1 after detaching c1, got %+v err=%v", det, err)
	}

	// 2. Exit while a client is attached keeps session until TTL or final detach.
	backend.Close("shared")
	if list := mux.List(); len(list) != 1 || list[0].Running {
		t.Fatalf("expected exited session retained while client attached, got %+v", list)
	}
	if _, err := mux.Detach(PTYAttachParams{ID: "shared", ClientID: a2.ClientID}); err != nil {
		t.Fatal(err)
	}
	if list := mux.List(); len(list) != 0 {
		t.Fatalf("expected exited session pruned immediately on last detach, got %+v", list)
	}

	// 3. Exit with zero clients attached prunes immediately.
	if _, err := mux.Create(PTYCreateParams{ID: "orphan", Shell: "bash"}); err != nil {
		t.Fatal(err)
	}
	backend.Close("orphan")
	if list := mux.List(); len(list) != 0 {
		t.Fatalf("expected unattached exited session pruned immediately, got %+v", list)
	}

	// 4. Exited session with stuck client prunes after exitedTTL.
	if _, err := mux.Create(PTYCreateParams{ID: "ttl-sess", Shell: "bash"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mux.Attach(PTYAttachParams{ID: "ttl-sess", ClientID: "stuck"}); err != nil {
		t.Fatal(err)
	}
	backend.Close("ttl-sess")
	time.Sleep(60 * time.Millisecond)
	if list := mux.List(); len(list) != 0 {
		t.Fatalf("expected exited session pruned after TTL, got %+v", list)
	}
}

func TestMuxConnBackpressureCloseNoLeakAndVersionEcho(t *testing.T) {
	ep := testEndpoint(t, "muxbp")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "8.1.0-test", Endpoint: ep})
	if err := srv.RegisterStream("flood.stream", func(ctx context.Context, raw json.RawMessage, send func(any, bool) error) error {
		var p struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(raw, &p)
		for i := range p.N {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := send(map[string]any{"i": i}, i == p.N-1); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	// Part A: Slow consumer backpressure & non-blocking close.
	baseGoroutines := runtime.NumGoroutine()
	client := NewClient(ep, time.Second)
	mc, err := client.DialMux(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mc.backpressureTimeout = 40 * time.Millisecond

	slow, err := mc.OpenStreamWithCredits(ctx, "flood.stream", map[string]any{"n": defaultSubscriberBuffer * 4}, defaultSubscriberBuffer*2)
	if err != nil {
		t.Fatal(err)
	}
	// Never read from slow; verify fast stream and ping still succeed.
	fast, err := mc.OpenStream(ctx, "flood.stream", map[string]any{"n": 3})
	if err != nil {
		t.Fatal(err)
	}
	var gotFast int
	for range fast.Chunks() {
		gotFast++
	}
	if gotFast != 3 {
		t.Fatalf("expected 3 fast chunks, got %d", gotFast)
	}
	var pong struct {
		Pong bool `json:"pong"`
	}
	pCtx, pCancel := context.WithTimeout(ctx, 2*time.Second)
	defer pCancel()
	if err := mc.Call(pCtx, "ping", nil, &pong); err != nil || !pong.Pong {
		t.Fatalf("ping blocked or failed under slow consumer: pong=%+v err=%v", pong, err)
	}
	// Wait for the unread slow stream to hit backpressureTimeout and close before draining.
	select {
	case <-slow.entry.done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for slow stream to close with SLOW_CLIENT")
	}
	// Drain slow channel; expect ErrCodeSlowClient.
	for range slow.Chunks() {
	}
	if slow.Err() == nil || !strings.Contains(slow.Err().Error(), ErrCodeSlowClient) {
		t.Fatalf("expected SLOW_CLIENT error on overflowed stream, got %v", slow.Err())
	}
	// Repeated Close calls are idempotent and non-blocking.
	slow.Close()
	slow.Close()
	if err := mc.Close(); err != nil {
		t.Fatalf("MuxConn.Close: %v", err)
	}
	// Allow brief goroutine wind-down.
	time.Sleep(50 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > baseGoroutines+6 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", baseGoroutines, after)
	}

	// Part B: Verify server echoes negotiated frame version (v9) on all frame types.
	conn, err := Dial(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	sendV9 := func(id, method string, params any) Frame {
		t.Helper()
		req, err := NewRequest(id, method, params)
		if err != nil {
			t.Fatal(err)
		}
		req.Version = 10
		if err := EncodeFrame(conn, req); err != nil {
			t.Fatal(err)
		}
		resp, err := DecodeFrame(conn)
		if err != nil {
			t.Fatal(err)
		}
		if resp.Version != 10 {
			t.Fatalf("%s echoed version %d, want 10 (frame=%+v)", method, resp.Version, resp)
		}
		return resp
	}

	sendV9("v10-sub", "subscribe", map[string]any{"topics": []string{"test.ev"}})
	if err := srv.Publish("test.ev", map[string]string{"ok": "1"}); err != nil {
		t.Fatal(err)
	}
	evFrame, err := DecodeFrame(conn)
	if err != nil || evFrame.Type != FrameTypeEvent || evFrame.Version != 10 {
		t.Fatalf("expected v10 event frame, got %+v err=%v", evFrame, err)
	}

	sendV9("v10-open", "stream.open", map[string]any{"streamId": "st-v10", "method": "flood.stream", "params": map[string]any{"n": 2}})
	seenEOF := false
	for !seenEOF {
		chFrame, err := DecodeFrame(conn)
		if err != nil {
			t.Fatal(err)
		}
		if chFrame.Type != FrameTypeStream || chFrame.Version != 10 {
			t.Fatalf("expected v10 stream frame, got %+v", chFrame)
		}
		seenEOF = chFrame.EOF
	}
	sendV9("v10-close", "stream.close", map[string]any{"streamId": "st-v10"})
	errResp := sendV9("v9-err", "no.such.method", nil)
	if errResp.Error == nil || !errors.Is(errResp.Error, errResp.Error) {
		t.Fatalf("expected error response, got %+v", errResp)
	}
}
