package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
)

type bridgeTestDPExec struct {
	mu      sync.Mutex
	evicted []string
}

func (e *bridgeTestDPExec) ExecSQL(_ context.Context, req daemon.DataPlaneSQLQueryRequest) (daemon.DataPlaneSQLQueryResult, daemon.DataPlanePoolMeta, error) {
	return daemon.DataPlaneSQLQueryResult{PoolID: req.ConnID, ConnID: req.ConnID, Engine: "sqlite", Columns: []string{"ok"}, Rows: [][]any{{1}}, RowCount: 1},
		daemon.DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "sqlite", Label: "SQL"}, nil
}

func (e *bridgeTestDPExec) StreamSQL(_ context.Context, streamID string, req daemon.DataPlaneSQLQueryRequest, send func(daemon.DataPlaneSQLStreamChunk) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	for i := range 3 {
		if err := send(daemon.DataPlaneSQLStreamChunk{StreamID: streamID, RowIndex: i, TotalRows: 3, Rows: [][]any{{i}}, Done: i == 2}); err != nil {
			return daemon.DataPlanePoolMeta{}, uint64(i), 0, err
		}
	}
	return daemon.DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "sqlite", Label: "SQL"}, 3, 3, nil
}

func (e *bridgeTestDPExec) ExecRedis(_ context.Context, req daemon.DataPlaneRedisExecRequest) (daemon.DataPlaneRedisExecResult, daemon.DataPlanePoolMeta, error) {
	return daemon.DataPlaneRedisExecResult{PoolID: req.ConnID, ConnID: req.ConnID, Output: `"PONG"`},
		daemon.DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Redis"}, nil
}

func (e *bridgeTestDPExec) StreamRedisMonitor(ctx context.Context, streamID string, req daemon.DataPlaneRedisMonitorRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	_ = send(daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: "monitor", Line: "ok"})
	<-ctx.Done()
	return daemon.DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Redis"}, 1, 2, nil
}

func (e *bridgeTestDPExec) StreamRedisPubSub(ctx context.Context, streamID string, req daemon.DataPlaneRedisPubSubRequest, send func(daemon.DataPlaneStreamEvent) error) (daemon.DataPlanePoolMeta, uint64, int64, error) {
	_ = send(daemon.DataPlaneStreamEvent{StreamID: streamID, Kind: "message", Channel: "ev", Payload: "hi"})
	<-ctx.Done()
	return daemon.DataPlanePoolMeta{ID: req.ConnID, ConnID: req.ConnID, Driver: "redis", Label: "Redis"}, 1, 2, nil
}

func (e *bridgeTestDPExec) EvictPool(poolID, connID, engineKind string) {
	e.mu.Lock()
	e.evicted = append(e.evicted, poolID)
	e.mu.Unlock()
}

func (e *bridgeTestDPExec) CancelStream(string) {}

func TestDaemonBridgeDataPlaneWrappersAndPTYCreditRefill(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.2.0-test", Endpoint: ep})
	broker := daemon.NewDBPoolBroker()
	dp := daemon.NewDataPlaneBroker(broker, true)
	exec := &bridgeTestDPExec{}
	dp.SetExecutor(exec)
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{Broker: broker, DataPlane: dp}); err != nil {
		t.Fatal(err)
	}
	ptyBackend := newFakeAppPTYBackend()
	mux := daemon.NewPTYMux(ptyBackend, srv)
	t.Cleanup(mux.CloseAll)
	if err := daemon.RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	// 1. Unary & stream data-plane wrappers.
	sqlRes, err := ExecDaemonSQLQuery(ctx, ep, daemon.DataPlaneSQLQueryRequest{ConnID: "s1", SQL: "SELECT 1"})
	if err != nil || sqlRes.RowCount != 1 {
		t.Fatalf("ExecDaemonSQLQuery got=%+v err=%v", sqlRes, err)
	}
	rRes, err := ExecDaemonRedisCommand(ctx, ep, daemon.DataPlaneRedisExecRequest{ConnID: "r1", Command: "PING"})
	if err != nil || !strings.Contains(rRes.Output, "PONG") {
		t.Fatalf("ExecDaemonRedisCommand got=%+v err=%v", rRes, err)
	}
	mc, ms, err := StreamDaemonSQLQuery(ctx, ep, daemon.DataPlaneSQLQueryRequest{ConnID: "s1", SQL: "SELECT 1"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	got := 0
	for fr := range ms.Chunks() {
		if !fr.EOF {
			got++
			_, _ = ms.GrantCredits(ctx, 1)
		}
	}
	ms.Close()
	_ = mc.Close()
	if got != 3 {
		t.Fatalf("expected 3 SQL stream chunks via bridge wrapper, got %d", got)
	}
	monMC, monMS, err := StreamDaemonRedisMonitor(ctx, ep, daemon.DataPlaneRedisMonitorRequest{ConnID: "r1", StreamID: "b-mon"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	<-monMS.Chunks()
	removed, err := CancelDaemonDataPlaneStream(ctx, ep, "b-mon")
	if err != nil || !removed {
		t.Fatalf("CancelDaemonDataPlaneStream got=%v err=%v", removed, err)
	}
	monMS.Close()
	_ = monMC.Close()

	evicted, err := EvictDaemonDataPlanePool(ctx, ep, "s1", true)
	if err != nil || !evicted {
		t.Fatalf("EvictDaemonDataPlanePool got=%v err=%v", evicted, err)
	}

	// 2. Verify attachDaemonPTY replenishes IPC v8 credits beyond DefaultStreamInitialCredits (64).
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnPTY = true
	forceOn := true
	var (
		mu      sync.Mutex
		emitted strings.Builder
	)
	m := NewTerminalModule()
	if err := m.Init(Deps{
		Paths:  p,
		Config: func() config.Config { return cfg },
		EventsEmit: func(name string, payload ...any) {
			if name == "pty:data:credit-pty" && len(payload) > 0 {
				if s, ok := payload[0].(string); ok {
					mu.Lock()
					emitted.WriteString(s)
					mu.Unlock()
				}
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	m.daemonEndpoint = ep
	m.daemonPTYForce = &forceOn
	defer func() { _ = m.Close() }()

	if err := m.api.StartLocalPTYWithShell("credit-pty", t.TempDir(), "bash", 80, 24); err != nil {
		t.Fatalf("StartLocalPTYWithShell: %v", err)
	}
	const totalLines = daemon.DefaultStreamInitialCredits + 40
	for i := range totalLines {
		if err := m.api.WriteLocalPTY("credit-pty", fmt.Sprintf("L%03d;", i)); err != nil {
			t.Fatalf("WriteLocalPTY %d: %v", i, err)
		}
	}
	lastMarker := fmt.Sprintf("L%03d;", totalLines-1)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := strings.Contains(emitted.String(), lastMarker)
		mu.Unlock()
		if ok {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	mu.Lock()
	gotLen := emitted.Len()
	mu.Unlock()
	t.Fatalf("expected PTY credit refill to deliver %q (> %d chunks), received %d bytes", lastMarker, daemon.DefaultStreamInitialCredits, gotLen)
}
