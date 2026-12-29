package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubDataPlaneExecutor struct {
	mu         sync.Mutex
	evicted    []string
	cancelled  []string
	sqlSent    atomic.Int32
	monStarted chan struct{}
	monExited  chan struct{}
	psStarted  chan struct{}
	psExited   chan struct{}
	lastSQLReq DataPlaneSQLQueryRequest
	lastRedis  DataPlaneRedisExecRequest
	lastMonReq DataPlaneRedisMonitorRequest
}

func (e *stubDataPlaneExecutor) ExecSQL(_ context.Context, req DataPlaneSQLQueryRequest) (DataPlaneSQLQueryResult, DataPlanePoolMeta, error) {
	e.mu.Lock()
	e.lastSQLReq = req
	e.mu.Unlock()
	meta := DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "sqlite", Label: "Test SQL", ActiveConns: 1, IdleConns: 0}
	return DataPlaneSQLQueryResult{PoolID: req.ConnID, ConnID: req.ConnID, Engine: "sqlite", Columns: []string{"n"}, Rows: [][]any{{42}}, RowCount: 1}, meta, nil
}

func (e *stubDataPlaneExecutor) StreamSQL(ctx context.Context, streamID string, req DataPlaneSQLQueryRequest, send func(DataPlaneSQLStreamChunk) error) (DataPlanePoolMeta, uint64, int64, error) {
	meta := DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "sqlite", Label: "Test SQL"}
	for i := 1; i <= 5; i++ {
		if ctx.Err() != nil {
			return meta, uint64(e.sqlSent.Load()), 0, ctx.Err()
		}
		if err := send(DataPlaneSQLStreamChunk{StreamID: streamID, RowIndex: i - 1, TotalRows: 5, Rows: [][]any{{i}}, Done: i == 5}); err != nil {
			return meta, uint64(e.sqlSent.Load()), 0, err
		}
		e.sqlSent.Add(1)
	}
	return meta, 5, 5, nil
}

func (e *stubDataPlaneExecutor) ExecRedis(_ context.Context, req DataPlaneRedisExecRequest) (DataPlaneRedisExecResult, DataPlanePoolMeta, error) {
	e.mu.Lock()
	e.lastRedis = req
	e.mu.Unlock()
	meta := DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Test Redis", ActiveConns: 1}
	return DataPlaneRedisExecResult{PoolID: req.ConnID, ConnID: req.ConnID, Output: `"PONG"`}, meta, nil
}

func (e *stubDataPlaneExecutor) StreamRedisMonitor(ctx context.Context, streamID string, req DataPlaneRedisMonitorRequest, send func(DataPlaneStreamEvent) error) (DataPlanePoolMeta, uint64, int64, error) {
	e.mu.Lock()
	e.lastMonReq = req
	e.mu.Unlock()
	if e.monStarted != nil {
		close(e.monStarted)
	}
	defer func() {
		if e.monExited != nil {
			close(e.monExited)
		}
	}()
	meta := DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Test Redis"}
	<-ctx.Done()
	return meta, 0, 0, nil
}

func (e *stubDataPlaneExecutor) StreamRedisPubSub(ctx context.Context, streamID string, req DataPlaneRedisPubSubRequest, send func(DataPlaneStreamEvent) error) (DataPlanePoolMeta, uint64, int64, error) {
	if e.psStarted != nil {
		close(e.psStarted)
	}
	defer func() {
		if e.psExited != nil {
			close(e.psExited)
		}
	}()
	meta := DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Test Redis"}
	if err := send(DataPlaneStreamEvent{StreamID: streamID, Kind: "message", Channel: "ch1", Payload: "hello"}); err != nil {
		return meta, 0, 0, err
	}
	<-ctx.Done()
	return meta, 1, 5, nil
}

func (e *stubDataPlaneExecutor) EvictPool(poolID, connID, engineKind string) {
	e.mu.Lock()
	e.evicted = append(e.evicted, fmt.Sprintf("%s:%s:%s", poolID, connID, engineKind))
	e.mu.Unlock()
}

func (e *stubDataPlaneExecutor) CancelStream(streamID string) {
	e.mu.Lock()
	e.cancelled = append(e.cancelled, streamID)
	e.mu.Unlock()
}

func TestDBPoolBrokerV3ExecutorCreditsAndCancel(t *testing.T) {
	ep := testEndpoint(t, "v8dpexec")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	broker := NewDBPoolBroker()
	dp := NewDataPlaneBroker(broker, false)
	exec := &stubDataPlaneExecutor{
		monStarted: make(chan struct{}),
		monExited:  make(chan struct{}),
		psStarted:  make(chan struct{}),
		psExited:   make(chan struct{}),
	}
	dp.SetExecutor(exec)
	var cbMu sync.Mutex
	var cbCancelled []string
	dp.SetOnCancelStream(func(id string) {
		exec.CancelStream(id)
		cbMu.Lock()
		cbCancelled = append(cbCancelled, id)
		cbMu.Unlock()
	})
	srv := NewServer(ServerConfig{Version: "9.2.0-test", Endpoint: ep})
	if err := RegisterIPCv8Handlers(srv, IPCv8Deps{Broker: broker, DataPlane: dp}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, time.Second)
	// Disabled ownDataPlane fails closed for exec RPCs.
	var sqlRes DataPlaneSQLQueryResult
	err = client.Call(ctx, "dataplane.sql.query", DataPlaneSQLQueryRequest{ConnID: "c-sql", SQL: "SELECT 42"}, &sqlRes)
	if err == nil || !strings.Contains(err.Error(), ErrDataPlaneNotOwned.Error()) {
		t.Fatalf("expected ErrDataPlaneNotOwned, got %v", err)
	}

	dp.SetOwned(true)
	if err := client.Call(ctx, "dataplane.sql.query", DataPlaneSQLQueryRequest{ConnID: "c-sql", SQL: "SELECT 42"}, &sqlRes); err != nil {
		t.Fatalf("dataplane.sql.query: %v", err)
	}
	if sqlRes.RowCount != 1 {
		t.Fatalf("unexpected sql result: %+v", sqlRes)
	}
	var rRes DataPlaneRedisExecResult
	if err := client.Call(ctx, "dataplane.redis.exec", DataPlaneRedisExecRequest{ConnID: "c-redis", Command: "PING"}, &rRes); err != nil || !strings.Contains(rRes.Output, "PONG") {
		t.Fatalf("dataplane.redis.exec got=%+v err=%v", rRes, err)
	}
	st := dp.Status()
	if st.ActivePools != 2 || st.TotalQueries != 2 {
		t.Fatalf("expected 2 live pools and 2 queries tracked, got %+v", st)
	}

	// Credit-bounded SQL stream pauses at 2 chunks and resumes on GrantCredits.
	mc, ms, err := client.OpenCreditStream(ctx, "dataplane.sql.stream", DataPlaneSQLQueryRequest{ConnID: "c-sql", SQL: "SELECT n FROM t", StreamID: "sql-s1"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ms.Close(); _ = mc.Close() }()
	for range 2 {
		if _, ok := <-ms.Chunks(); !ok {
			t.Fatal("sql stream closed prematurely")
		}
	}
	time.Sleep(50 * time.Millisecond)
	if got := exec.sqlSent.Load(); got != 2 {
		t.Fatalf("expected SQL stream paused at 2 chunks, got %d", got)
	}
	if _, err := ms.GrantCredits(ctx, 3); err != nil {
		t.Fatalf("GrantCredits: %v", err)
	}
	rest := 0
	for fr := range ms.Chunks() {
		if !fr.EOF {
			rest++
		}
	}
	if rest != 3 {
		t.Fatalf("expected 3 remaining SQL chunks, got %d", rest)
	}

	// Monitor cancel via dataplane.stream.cancel unwinds executor goroutine cleanly.
	monMC, monMS, err := client.OpenCreditStream(ctx, "dataplane.redis.monitor", DataPlaneRedisMonitorRequest{ConnID: "c-redis", StreamID: "mon-s1"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { monMS.Close(); _ = monMC.Close() }()
	select {
	case <-exec.monStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("monitor stream never started")
	}
	var cancelAck struct {
		Removed bool `json:"removed"`
	}
	if err := client.Call(ctx, "dataplane.stream.cancel", map[string]string{"streamId": "mon-s1"}, &cancelAck); err != nil || !cancelAck.Removed {
		t.Fatalf("dataplane.stream.cancel got=%+v err=%v", cancelAck, err)
	}
	select {
	case <-exec.monExited:
	case <-time.After(2 * time.Second):
		t.Fatal("monitor stream did not exit after dataplane.stream.cancel")
	}

	// PubSub stream cancels on EvictPool and pinned pool refuses non-force eviction.
	if _, err := broker.PinTx("c-redis", "tx-1"); err != nil {
		t.Fatal(err)
	}
	psMC, psMS, err := client.OpenCreditStream(ctx, "dataplane.redis.pubsub", DataPlaneRedisPubSubRequest{ConnID: "c-redis", Channels: []string{"ch1"}, StreamID: "ps-s1"}, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { psMS.Close(); _ = psMC.Close() }()
	select {
	case <-exec.psStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("pubsub stream never started")
	}
	if _, err := dp.EvictPool("c-redis", false); !errors.Is(err, ErrPoolPinned) {
		t.Fatalf("expected ErrPoolPinned on non-force evict, got %v", err)
	}
	evicted, err := dp.EvictPool("c-redis", true)
	if err != nil || !evicted {
		t.Fatalf("force EvictPool failed: evicted=%v err=%v", evicted, err)
	}
	select {
	case <-exec.psExited:
	case <-time.After(2 * time.Second):
		t.Fatal("pubsub stream did not exit after pool eviction")
	}
	exec.mu.Lock()
	ev := append([]string(nil), exec.evicted...)
	exec.mu.Unlock()
	if len(ev) != 1 || ev[0] != "c-redis:c-redis:redis" {
		t.Fatalf("unexpected executor evict calls: %v", ev)
	}
	cbMu.Lock()
	cbLen := len(cbCancelled)
	cbMu.Unlock()
	if cbLen < 2 {
		t.Fatalf("expected onCancelStream invoked for cancelled streams, got %d", cbLen)
	}
}

func TestStreamPTYWithCreditsBackpressure(t *testing.T) {
	ep := testEndpoint(t, "ptycredits")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "9.2.0-test", Endpoint: ep})
	ptyBackend := newFakePTYBackend()
	mux := NewPTYMux(ptyBackend, srv)
	t.Cleanup(mux.CloseAll)
	if err := RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, time.Second)
	if _, err := client.CreatePTY(ctx, PTYCreateParams{ID: "cred-1", Shell: "bash"}); err != nil {
		t.Fatal(err)
	}
	baseG := runtime.NumGoroutine()
	mc, ms, err := client.StreamPTYWithCredits(ctx, PTYAttachParams{ID: "cred-1"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	// Emit the first 2 chunks sequentially after opening so subscribeOutput does not coalesce them.
	for i := range 2 {
		ptyBackend.emit("cred-1", []byte(fmt.Sprintf("line-%d\n", i)))
		select {
		case fr := <-ms.Chunks():
			var ev PTYDataEvent
			if err := json.Unmarshal(fr.Params, &ev); err != nil {
				t.Fatal(err)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out reading initial credit-bounded PTY chunk %d", i)
		}
	}
	// Now both initial credits are exhausted; emitting 3 more chunks must pause until GrantCredits.
	for i := 2; i < 5; i++ {
		ptyBackend.emit("cred-1", []byte(fmt.Sprintf("line-%d\n", i)))
	}
	select {
	case <-ms.Chunks():
		t.Fatal("expected PTY stream paused after exhausting 2 credits")
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := ms.GrantCredits(ctx, 4); err != nil {
		t.Fatalf("GrantCredits: %v", err)
	}
	got := 2
	for got < 5 {
		select {
		case fr := <-ms.Chunks():
			if !fr.EOF {
				got++
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for remaining PTY chunks (got=%d)", got)
		}
	}
	ms.Close()
	_ = mc.Close()
	time.Sleep(40 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > baseG+4 {
		t.Fatalf("possible goroutine leak after credit PTY stream close: before=%d after=%d", baseG, after)
	}
}
