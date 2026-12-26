package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

func TestWindowSyncV7StateLocksAndMCPFailClosed(t *testing.T) {
	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(p)
	cfg.Daemon.OwnProxy = true
	cfg.Daemon.OwnTunnels = false
	cfg.Daemon.OwnScheduler = true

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

	own := DaemonOwnershipConfigFromConfig(cfg.Daemon)
	if !own.OwnProxy || own.OwnTunnels || !own.OwnScheduler {
		t.Fatalf("unexpected ownership mapping: %+v", own)
	}

	ws := "C:/app"
	ov := "dev"
	panes := []daemon.DetachedPaneState{{PaneID: "pane-1", WindowID: "win-1", ModuleID: "database", Title: "DB token=supersecret"}}
	st, err := a.shellAPI.SetWindowSyncState(daemon.WindowStatePatch{
		ActiveWorkspace: &ws,
		ActiveOverlay:   &ov,
		DetachedPanes:   &panes,
	})
	if err != nil {
		t.Fatalf("SetWindowSyncState: %v", err)
	}
	if st.ActiveWorkspace != ws || st.ActiveOverlay != ov || len(st.DetachedPanes) != 1 || st.Version != 1 {
		t.Fatalf("unexpected state: %+v", st)
	}
	got := a.shellAPI.GetWindowSyncState()
	if got.Version != 1 || got.ActiveOverlay != ov {
		t.Fatalf("GetWindowSyncState mismatch: %+v", got)
	}

	if err := a.shellAPI.AcquireWindowConnectionLock("c1", "db", "win-1", false); err != nil {
		t.Fatalf("AcquireWindowConnectionLock win-1: %v", err)
	}
	if err := a.shellAPI.AcquireWindowConnectionLock("c1", "db", "win-2", false); err == nil {
		t.Fatal("expected exclusive connection lock conflict")
	}
	if err := a.shellAPI.AcquireWindowConnectionLock("c1", "db", "win-2", true); err != nil {
		t.Fatalf("expected shared read-only lock allowed: %v", err)
	}
	if !a.shellAPI.ReleaseWindowConnectionLock("c1", "win-1") {
		t.Fatal("expected ReleaseWindowConnectionLock true")
	}

	// Verify MCP interactive-write remains fail-closed when no GUI approver/window is attached.
	if err := a.requestMCPWriteApprovalErr("services_restart", json.RawMessage(`{"id":"nginx"}`)); !errors.Is(err, ErrMCPNoGUIApprover) {
		t.Fatalf("expected ErrMCPNoGUIApprover when no GUI window attached, got %v", err)
	}
}

func TestDaemonBridgeV7IPCv6RoundTrip(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "7.0.0-test", Endpoint: ep})
	po := daemon.NewProxyOwner(true, nil)
	to := daemon.NewTunnelOwner(true, nil)
	so := daemon.NewSchedulerOwner(true, func(_ context.Context, j daemon.ScheduledJob) (string, error) {
		return "ok:" + j.ID, nil
	})
	_ = so.UpsertJob(daemon.ScheduledJob{ID: "j1", Name: "Job 1", Enabled: true})
	broker := daemon.NewDBPoolBroker()
	hub := daemon.NewWindowSyncHub()
	if err := daemon.RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterPoolBrokerUpsertHandler(srv, broker); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterWindowLockHandlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterIPCv6Handlers(srv, daemon.IPCv6Deps{Proxy: po, Tunnels: to, Scheduler: so, Hub: hub}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	if st, err := ReloadDaemonProxy(ctx, ep); err != nil || !st.Owned || st.ReloadCount != 1 {
		t.Fatalf("ReloadDaemonProxy got=%+v err=%v", st, err)
	}
	if _, err := UpDaemonTunnel(ctx, ep, daemon.TunnelUpRequest{ID: "t1", LocalAddr: "127.0.0.1:15433", RemoteAddr: "db:5432"}); err != nil {
		t.Fatalf("UpDaemonTunnel: %v", err)
	}
	if list, err := ListDaemonTunnels(ctx, ep); err != nil || len(list) != 1 {
		t.Fatalf("ListDaemonTunnels got=%+v err=%v", list, err)
	}
	if _, err := DownDaemonTunnel(ctx, ep, "t1"); err != nil {
		t.Fatalf("DownDaemonTunnel: %v", err)
	}
	if jobs, err := ListDaemonJobs(ctx, ep); err != nil || len(jobs) != 1 {
		t.Fatalf("ListDaemonJobs got=%+v err=%v", jobs, err)
	}
	if run, err := TriggerDaemonJob(ctx, ep, "j1"); err != nil || run.Summary != "ok:j1" {
		t.Fatalf("TriggerDaemonJob got=%+v err=%v", run, err)
	}
	if hist, err := ListDaemonJobHistory(ctx, ep, "j1", 5); err != nil || len(hist) != 1 {
		t.Fatalf("ListDaemonJobHistory got=%+v err=%v", hist, err)
	}
	snap := GetDaemonOwnershipSnapshot(ctx, ep)
	if !snap.Reachable || snap.ProtocolVersion != daemon.ProtocolVersion || !snap.Proxy.Owned {
		t.Fatalf("unexpected GetDaemonOwnershipSnapshot: %+v", snap)
	}
	if err := UpsertDaemonDBPool(ctx, ep, daemon.PoolEntry{ID: "p-test", ConnID: "c-test", Driver: "sqlite", Label: "Test", ActiveConns: 1, TotalQueries: 2}); err != nil {
		t.Fatalf("UpsertDaemonDBPool: %v", err)
	}
	if broker.Stats().TotalPools != 1 {
		t.Fatalf("expected 1 tracked pool, got %+v", broker.Stats())
	}
	if err := EvictDaemonDBPool(ctx, ep, "p-test"); err != nil {
		t.Fatalf("EvictDaemonDBPool: %v", err)
	}
	if broker.Stats().TotalPools != 0 {
		t.Fatalf("expected 0 tracked pools after evict, got %+v", broker.Stats())
	}
	if err := AcquireDaemonWindowLock(ctx, ep, daemon.ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "w1"}); err != nil {
		t.Fatalf("AcquireDaemonWindowLock: %v", err)
	}
	if err := AcquireDaemonWindowLock(ctx, ep, daemon.ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "w2"}); err == nil {
		t.Fatal("expected lock conflict via AcquireDaemonWindowLock")
	}
	if released, err := ReleaseDaemonWindowLock(ctx, ep, "c1", "w1"); err != nil || !released {
		t.Fatalf("ReleaseDaemonWindowLock got=%v err=%v", released, err)
	}
}
