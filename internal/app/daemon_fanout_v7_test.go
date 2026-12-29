package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/store"
)

func TestDaemonFanOutFullSubscriptionsAndProxyTap(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "8.1.0-test", Endpoint: ep})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	gotLog := make(chan logs.Entry, 1)
	gotSvc := make(chan daemon.ServiceStateEvent, 1)
	gotTap := make(chan json.RawMessage, 1)
	gotWinState := make(chan daemon.WindowState, 1)
	gotWinSync := make(chan daemon.WindowSyncMessage, 1)
	gotPool := make(chan string, 1)
	gotMCP := make(chan string, 1)

	fo, err := StartDaemonFanOutWithHandlers(ctx, ep, DaemonFanOutHandlers{
		OnLog:         func(e logs.Entry) { gotLog <- e },
		OnState:       func(ev daemon.ServiceStateEvent) { gotSvc <- ev },
		OnProxyTap:    func(raw json.RawMessage) { gotTap <- raw },
		OnWindowState: func(st daemon.WindowState) { gotWinState <- st },
		OnWindowSync:  func(msg daemon.WindowSyncMessage) { gotWinSync <- msg },
		OnDBPool:      func(ev string, _ json.RawMessage) { gotPool <- ev },
		OnMCP:         func(ev string, _ json.RawMessage) { gotMCP <- ev },
	})
	if err != nil {
		t.Fatalf("StartDaemonFanOutWithHandlers: %v", err)
	}
	defer fo.Close()

	_ = srv.Publish(daemon.EventLogLive, logs.Entry{Source: "php", Level: "info", Message: "ready"})
	_ = srv.Publish(daemon.EventServiceState, daemon.ServiceStateEvent{ID: "php", Event: "started"})
	_ = srv.Publish(daemon.EventProxyTap, daemon.ProxyTapEvent{Method: "GET", URL: "/health", Host: "app.test", StatusCode: 200})
	_ = srv.Publish("window.state", daemon.WindowState{ActiveOverlay: "staging", Version: 3})
	_ = srv.Publish("window.sync", daemon.WindowSyncMessage{Topic: "workspace.changed", Seq: 7})
	_ = srv.Publish("db.pool.evicted", map[string]string{"poolId": "p1"})
	_ = srv.Publish(daemon.EventMCPApprovalRequest, daemon.MCPApprovalRequest{ID: "a1", Tool: "service_restart"})

	timeout := time.After(2 * time.Second)
	for range 7 {
		select {
		case e := <-gotLog:
			if e.Message != "ready" {
				t.Fatalf("unexpected log: %+v", e)
			}
		case ev := <-gotSvc:
			if ev.ID != "php" {
				t.Fatalf("unexpected service event: %+v", ev)
			}
		case raw := <-gotTap:
			if !strings.Contains(string(raw), "/health") {
				t.Fatalf("unexpected proxy tap: %s", string(raw))
			}
		case st := <-gotWinState:
			if st.ActiveOverlay != "staging" || st.Version != 3 {
				t.Fatalf("unexpected window.state: %+v", st)
			}
		case msg := <-gotWinSync:
			if msg.Topic != "workspace.changed" || msg.Seq != 7 {
				t.Fatalf("unexpected window.sync: %+v", msg)
			}
		case ev := <-gotPool:
			if ev != "db.pool.evicted" {
				t.Fatalf("unexpected db.pool event: %q", ev)
			}
		case ev := <-gotMCP:
			if ev != daemon.EventMCPApprovalRequest {
				t.Fatalf("unexpected mcp event: %q", ev)
			}
		case <-timeout:
			t.Fatal("timed out waiting for all 7 DaemonFanOut event routes")
		}
	}
}

func TestInProcessMCPHubSSEAndCapabilities(t *testing.T) {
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

	// Verify initialize advertises tools.listChanged and resources.subscribe.
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(buf.String(), `"listChanged":true`) || !strings.Contains(buf.String(), `"subscribe":true`) {
		t.Fatalf("in-process initialize missing capabilities: %s", buf.String())
	}

	// Verify retired /mcp/events returns 404 and unified GET /mcp receives notifications.
	retiredReq, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, st.URL+"/events", nil)
	retiredReq.Header.Set("Authorization", "Bearer "+token)
	retiredResp, err := http.DefaultClient.Do(retiredReq)
	if err != nil || retiredResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected retired GET /mcp/events to return 404, got resp=%v err=%v", retiredResp, err)
	}
	_ = retiredResp.Body.Close()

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

	if n := a.NotifyMCPToolsListChanged(); n != 1 {
		t.Fatalf("expected 1 subscriber notified for tools/list_changed, got %d", n)
	}
	if n := a.NotifyMCPResourcesUpdated("dev0://sites"); n != 1 {
		t.Fatalf("expected 1 subscriber notified for resources/updated, got %d", n)
	}
	sc := bufio.NewScanner(sseResp.Body)
	var frames []string
	for len(frames) < 2 && sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "data: ") {
			frames = append(frames, line)
		}
	}
	if len(frames) != 2 || !strings.Contains(frames[0], MCPNotifyToolsListChanged) || !strings.Contains(frames[1], "dev0://sites") {
		t.Fatalf("unexpected in-process SSE frames: %v", frames)
	}
}
