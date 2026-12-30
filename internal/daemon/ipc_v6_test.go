package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestIPCv6NegotiationAndOwnershipRPCs(t *testing.T) {
	ep := testEndpoint(t, "v6")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "7.0.0-test", Endpoint: ep})
	broker := NewDBPoolBroker()
	hub := NewWindowSyncHub()
	proxyOwner := NewProxyOwner(false, nil)
	tunnelOwner := NewTunnelOwner(true, nil)
	schedOwner := NewSchedulerOwner(true, func(_ context.Context, job ScheduledJob) (string, error) {
		if job.ID == "fail-job" {
			return "", errors.New("boom")
		}
		return "ran " + job.Name, nil
	})
	if err := schedOwner.UpsertJob(ScheduledJob{ID: "backup-daily", Name: "Daily Backup", Schedule: "@daily", Kind: "backup", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := schedOwner.UpsertJob(ScheduledJob{ID: "fail-job", Name: "Fail Job", Kind: "custom", Enabled: true}); err != nil {
		t.Fatal(err)
	}

	if err := RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatalf("RegisterIPCv5Handlers: %v", err)
	}
	if err := RegisterIPCv6Handlers(srv, IPCv6Deps{
		Proxy:     proxyOwner,
		Tunnels:   tunnelOwner,
		Scheduler: schedOwner,
		Hub:       hub,
	}); err != nil {
		t.Fatalf("RegisterIPCv6Handlers: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() {
		cancel()
		<-done //nolint:errcheck
	}()

	client := NewClient(ep, DefaultDialTimeout)

	// Handshake: v11 & v10 accepted, v9, v8, v7, v6 & v5 retired.
	h11, err := client.Hello(ctx, HelloParams{ClientProtocol: 11, RequestedCapabilities: []string{"proxy.owner", "tunnel.owner", "jobs.owner", "window.state.v2", "db.pool", "window.sync"}})
	if err != nil || h11.ProtocolVersion != 11 || h11.MinProtocolVersion != 10 || len(h11.MatchedCapabilities) != 6 {
		t.Fatalf("unexpected v11 handshake: res=%+v err=%v", h11, err)
	}
	h10, err := client.Hello(ctx, HelloParams{ClientProtocol: 10})
	if err != nil || h10.ProtocolVersion != 10 || h10.ServerProtocolVersion != 11 {
		t.Fatalf("unexpected v10 handshake: res=%+v err=%v", h10, err)
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 9}); err == nil {
		t.Fatal("expected v9 handshake retired/rejected")
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 8}); err == nil {
		t.Fatal("expected v8 handshake retired/rejected")
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 7}); err == nil {
		t.Fatal("expected v7 handshake retired/rejected")
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 6}); err == nil {
		t.Fatal("expected v6 handshake retired/rejected")
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 5}); err == nil {
		t.Fatal("expected v5 handshake retired/rejected")
	}

	// proxy.{status,reload} respects ownership toggle.
	var pStat ProxyOwnerStatus
	if err := client.Call(ctx, "proxy.status", nil, &pStat); err != nil || pStat.Owned {
		t.Fatalf("proxy.status expected owned=false: st=%+v err=%v", pStat, err)
	}
	if err := client.Call(ctx, "proxy.reload", nil, &pStat); err == nil {
		t.Fatal("expected proxy.reload rejected when unowned")
	}
	proxyOwner.SetOwned(true)
	if err := client.Call(ctx, "proxy.reload", nil, &pStat); err != nil || pStat.ReloadCount != 1 || !pStat.Running {
		t.Fatalf("proxy.reload owned got=%+v err=%v", pStat, err)
	}

	// tunnel.{up,list,down} enforces loopback-only and fail-closed confirmProd.
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "bad-bind", LocalAddr: "0.0.0.0:5432", RemoteAddr: "db:5432"}, nil); err == nil {
		t.Fatal("expected non-loopback localAddr rejected")
	}
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "prod-db", LocalAddr: "127.0.0.1:15432", RemoteAddr: "prod:5432", Env: "production"}, nil); err == nil {
		t.Fatal("expected production tunnel without confirmProd rejected")
	}
	var tr TunnelRecord
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "prod-db", Name: "Prod DB", LocalAddr: "127.0.0.1:15432", RemoteAddr: "prod:5432", Env: "production", ConfirmProd: true}, &tr); err != nil || tr.State != "up" {
		t.Fatalf("tunnel.up prod confirmed got=%+v err=%v", tr, err)
	}
	var tunnels []TunnelRecord
	if err := client.Call(ctx, "tunnel.list", nil, &tunnels); err != nil || len(tunnels) != 1 || tunnels[0].ID != "prod-db" {
		t.Fatalf("tunnel.list got=%+v err=%v", tunnels, err)
	}
	if err := client.Call(ctx, "tunnel.down", map[string]string{"id": "prod-db"}, &tr); err != nil || tr.State != "down" {
		t.Fatalf("tunnel.down got=%+v err=%v", tr, err)
	}

	// jobs.{list,trigger,history}
	var jobs []ScheduledJob
	if err := client.Call(ctx, "jobs.list", nil, &jobs); err != nil || len(jobs) != 2 {
		t.Fatalf("jobs.list got=%+v err=%v", jobs, err)
	}
	var run JobHistoryEntry
	if err := client.Call(ctx, "jobs.trigger", map[string]string{"jobId": "backup-daily"}, &run); err != nil || run.Status != "ok" || run.Summary != "ran Daily Backup" {
		t.Fatalf("jobs.trigger ok got=%+v err=%v", run, err)
	}
	if err := client.Call(ctx, "jobs.trigger", map[string]string{"jobId": "fail-job"}, &run); err == nil {
		t.Fatal("expected fail-job trigger error")
	}
	var hist []JobHistoryEntry
	if err := client.Call(ctx, "jobs.history", map[string]any{"limit": 10}, &hist); err != nil || len(hist) != 2 || hist[0].JobID != "fail-job" {
		t.Fatalf("jobs.history got=%+v err=%v", hist, err)
	}

	// window.state.{set,get} + connection lock presence
	ws := "C:/projects/app"
	ov := "staging"
	panes := []DetachedPaneState{{PaneID: "pane-db", WindowID: "win-db", ModuleID: "database", Title: "DB"}}
	locks := []ConnectionLockEntry{{ConnID: "db-1", Kind: "db", WindowID: "win-db", ReadOnly: false}}
	var st WindowState
	if err := client.Call(ctx, "window.state.set", WindowStatePatch{
		ActiveWorkspace: &ws,
		ActiveOverlay:   &ov,
		DetachedPanes:   &panes,
		ConnectionLocks: &locks,
		UpdatedBy:       "win-main",
	}, &st); err != nil {
		t.Fatalf("window.state.set: %v", err)
	}
	if st.ActiveWorkspace != ws || st.ActiveOverlay != ov || len(st.DetachedPanes) != 1 || len(st.ConnectionLocks) != 1 || st.Version != 1 {
		t.Fatalf("unexpected window state: %+v", st)
	}
	var got WindowState
	if err := client.Call(ctx, "window.state.get", nil, &got); err != nil || got.Version != 1 || got.ActiveOverlay != ov {
		t.Fatalf("window.state.get got=%+v err=%v", got, err)
	}

	// Exclusive lock conflict check; read-only shared lock allowed.
	if err := hub.AcquireConnectionLock(ConnectionLockEntry{ConnID: "db-1", Kind: "db", WindowID: "win-2", ReadOnly: false}); err == nil {
		t.Fatal("expected exclusive connection lock conflict")
	}
	if err := hub.AcquireConnectionLock(ConnectionLockEntry{ConnID: "db-1", Kind: "db", WindowID: "win-2", ReadOnly: true}); err != nil {
		t.Fatalf("expected shared read-only lock allowed, got %v", err)
	}
	if !hub.ReleaseConnectionLock("db-1", "win-db") {
		t.Fatal("expected ReleaseConnectionLock true")
	}

	// Verify v5 event broadcast still works alongside v6.
	ch, cancelSub, err := hub.Subscribe("win-peer")
	if err != nil {
		t.Fatal(err)
	}
	defer cancelSub()
	if err := client.Call(ctx, "window.broadcast", WindowSyncMessage{Topic: "ping.v5", SourceWindow: "win-main", Payload: json.RawMessage(`{"ok":true}`)}, nil); err != nil {
		t.Fatalf("v5 window.broadcast failed under v6: %v", err)
	}
	select {
	case msg := <-ch:
		if msg.Topic != "ping.v5" {
			t.Fatalf("unexpected v5 msg: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for v5 broadcast")
	}
}

type authLockTunnelHook struct {
	locked bool
}

func (h *authLockTunnelHook) Up(_ context.Context, req TunnelUpRequest) (TunnelRecord, error) {
	if h.locked {
		return TunnelRecord{}, ErrTunnelAuthLocked
	}
	return TunnelRecord{ID: req.ID, Kind: req.Kind, HostID: req.HostID, LocalAddr: req.LocalAddr, RemoteAddr: req.RemoteAddr, State: "up"}, nil
}

func (h *authLockTunnelHook) Down(_ context.Context, _ string) error { return nil }

func TestTunnelKindsAuthLockedPoolUpsertAndWindowLocks(t *testing.T) {
	ep := testEndpoint(t, "v6-w1")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "7.0.0-test", Endpoint: ep})
	broker := NewDBPoolBroker()
	hub := NewWindowSyncHub()
	hook := &authLockTunnelHook{locked: true}
	to := NewTunnelOwner(true, hook)

	if err := RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatal(err)
	}
	if err := RegisterPoolBrokerUpsertHandler(srv, broker); err != nil {
		t.Fatal(err)
	}
	if err := RegisterWindowLockHandlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	if err := RegisterIPCv6Handlers(srv, IPCv6Deps{Tunnels: to, Hub: hub}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, DefaultDialTimeout)

	// Invalid kind rejected.
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "bad-kind", Kind: "udp", LocalAddr: "127.0.0.1:10001", RemoteAddr: "db:5432"}, nil); err == nil {
		t.Fatal("expected invalid tunnel kind rejected")
	}
	// SOCKS requires loopback LocalAddr.
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "bad-socks", Kind: "socks", LocalAddr: "0.0.0.0:1080"}, nil); err == nil {
		t.Fatal("expected non-loopback socks bind rejected")
	}
	// Remote requires loopback RemoteAddr.
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "bad-rem", Kind: "remote", LocalAddr: "127.0.0.1:3000", RemoteAddr: "0.0.0.0:8080"}, nil); err == nil {
		t.Fatal("expected non-loopback remote bind rejected")
	}
	// Auth-locked keyring returns retryable error and records auth_locked state.
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "t-lock", HostID: "ssh-1", Kind: "socks", LocalAddr: "127.0.0.1:11080"}, nil); err == nil {
		t.Fatal("expected ErrTunnelAuthLocked error over IPC")
	}
	var list []TunnelRecord
	if err := client.Call(ctx, "tunnel.list", nil, &list); err != nil || len(list) != 1 || list[0].State != "auth_locked" || !list[0].AuthLocked || !list[0].Retryable {
		t.Fatalf("expected auth_locked retryable tunnel record, got list=%+v err=%v", list, err)
	}
	// Retry succeeds after keyring unlock.
	hook.locked = false
	var rec TunnelRecord
	if err := client.Call(ctx, "tunnel.up", TunnelUpRequest{ID: "t-lock", HostID: "ssh-1", Kind: "socks", LocalAddr: "127.0.0.1:11080"}, &rec); err != nil || rec.State != "up" || rec.Kind != "socks" || rec.RemoteAddr != "SOCKS5" {
		t.Fatalf("expected retryable socks tunnel up, got rec=%+v err=%v", rec, err)
	}

	// db.pool.upsert populates DBPoolBroker.
	if err := client.Call(ctx, "db.pool.upsert", PoolEntry{ID: "p1", ConnID: "c1", Driver: "sqlite", Label: "Main", ActiveConns: 1, TotalQueries: 4}, nil); err != nil {
		t.Fatalf("db.pool.upsert: %v", err)
	}
	var stats PoolStats
	if err := client.Call(ctx, "db.pool.stats", nil, &stats); err != nil || stats.TotalPools != 1 || stats.TotalQueries != 4 {
		t.Fatalf("unexpected pool stats: %+v err=%v", stats, err)
	}

	// window.lock.{acquire,release}
	if err := client.Call(ctx, "window.lock.acquire", ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "win-1"}, nil); err != nil {
		t.Fatalf("window.lock.acquire win-1: %v", err)
	}
	if err := client.Call(ctx, "window.lock.acquire", ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "win-2"}, nil); err == nil {
		t.Fatal("expected exclusive conflict on win-2")
	}
	if err := client.Call(ctx, "window.lock.acquire", ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "win-2", ReadOnly: true}, nil); err != nil {
		t.Fatalf("expected read-only shared lock allowed: %v", err)
	}
	var rel map[string]any
	if err := client.Call(ctx, "window.lock.release", map[string]string{"connId": "c1", "windowId": "win-1"}, &rel); err != nil || rel["released"] != true {
		t.Fatalf("unexpected window.lock.release result: %+v err=%v", rel, err)
	}
}
