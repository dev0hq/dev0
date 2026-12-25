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
		<-done
	}()

	client := NewClient(ep, DefaultDialTimeout)

	// Handshake: v6 & v5 accepted, v4 retired.
	h6, err := client.Hello(ctx, HelloParams{ClientProtocol: 6, RequestedCapabilities: []string{"proxy.owner", "tunnel.owner", "jobs.owner", "window.state.v2", "db.pool", "window.sync"}})
	if err != nil || h6.ProtocolVersion != 6 || h6.MinProtocolVersion != 5 || len(h6.MatchedCapabilities) != 6 {
		t.Fatalf("unexpected v6 handshake: res=%+v err=%v", h6, err)
	}
	h5, err := client.Hello(ctx, HelloParams{ClientProtocol: 5})
	if err != nil || h5.ProtocolVersion != 5 || h5.ServerProtocolVersion != 6 {
		t.Fatalf("unexpected v5 handshake: res=%+v err=%v", h5, err)
	}
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 4}); err == nil {
		t.Fatal("expected v4 handshake retired/rejected")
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
