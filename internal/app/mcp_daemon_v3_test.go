package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

type fakeAppPTYBackend struct {
	mu      sync.Mutex
	onData  map[string]func([]byte)
	onExit  map[string]func(uint32, error)
	written map[string][]string
	envs    map[string][]string
}

func newFakeAppPTYBackend() *fakeAppPTYBackend {
	return &fakeAppPTYBackend{
		onData:  make(map[string]func([]byte)),
		onExit:  make(map[string]func(uint32, error)),
		written: make(map[string][]string),
		envs:    make(map[string][]string),
	}
}

func (f *fakeAppPTYBackend) StartWithShellBytes(id, _, _ string, env []string, _, _ int, onData func([]byte), onExit func(uint32, error)) error {
	f.mu.Lock()
	f.onData[id] = onData
	f.onExit[id] = onExit
	f.envs[id] = append([]string(nil), env...)
	f.mu.Unlock()
	return nil
}

func (f *fakeAppPTYBackend) Write(id, data string) error {
	f.mu.Lock()
	f.written[id] = append(f.written[id], data)
	cb := f.onData[id]
	f.mu.Unlock()
	if cb != nil {
		cb([]byte("ack:" + data))
	}
	return nil
}

func (f *fakeAppPTYBackend) Resize(string, int, int) error { return nil }

func (f *fakeAppPTYBackend) Close(id string) {
	f.mu.Lock()
	cb := f.onExit[id]
	delete(f.onData, id)
	delete(f.onExit, id)
	f.mu.Unlock()
	if cb != nil {
		cb(0, nil)
	}
}

func (f *fakeAppPTYBackend) CloseAll() {
	f.mu.Lock()
	ids := make([]string, 0, len(f.onData))
	for id := range f.onData {
		ids = append(ids, id)
	}
	f.mu.Unlock()
	for _, id := range ids {
		f.Close(id)
	}
}

type stubAppMCPBackend struct{}

func (b *stubAppMCPBackend) Version() string { return "9.2.0-test" }
func (b *stubAppMCPBackend) ListTools() []daemon.MCPToolSpec {
	return []daemon.MCPToolSpec{{Name: "service_restart", Mutating: true, InputSchema: map[string]any{"type": "object"}}}
}
func (b *stubAppMCPBackend) CallTool(_ context.Context, _ string, _ map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}
func (b *stubAppMCPBackend) ListResources() []daemon.MCPResourceSpec {
	return []daemon.MCPResourceSpec{{URI: "dev0://topology", Name: "Topology", MimeType: "application/json"}}
}
func (b *stubAppMCPBackend) ReadResource(_ context.Context, uri string) (any, error) {
	return map[string]any{"uri": uri}, nil
}
func (b *stubAppMCPBackend) ListPrompts() []daemon.MCPPromptSpec { return nil }
func (b *stubAppMCPBackend) GetPrompt(string, map[string]string) (map[string]any, error) {
	return nil, errors.New("not found")
}
func (b *stubAppMCPBackend) IsProdCall(string, json.RawMessage) bool { return false }
func (b *stubAppMCPBackend) Audit(string, string, string, string)    {}

func TestMCPDaemonHubFailClosedAndSSENotifications(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "9.2.0-test", Endpoint: ep})
	hub := daemon.NewMCPHubV3(daemon.MCPHubV3Config{
		Owned:     true,
		Mode:      daemon.MCPModeInteractiveWrite,
		Backend:   &stubAppMCPBackend{},
		IPCServer: srv,
		Redact:    store.Redact,
	})
	if err := srv.Register("mcp.hub.start", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Mode string `json:"mode"`
			Port int    `json:"port"`
		}
		_ = json.Unmarshal(params, &req)
		st, tok, sErr := hub.Start(req.Mode, req.Port)
		if sErr != nil {
			return nil, sErr
		}
		return map[string]any{"status": st, "token": tok}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Register("mcp.hub.stop", func(_ context.Context, _ json.RawMessage) (any, error) {
		return hub.Status(), hub.Stop()
	}); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterIPCv7Handlers(srv, daemon.IPCv7Deps{MCP: hub}); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterIPCv8Handlers(srv, daemon.IPCv8Deps{MCP: hub}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.MCP.Enabled = true
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnMCP = true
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
	a.inProcess = false
	a.mcpHub().daemonEndpoint = ep

	// Start via App API which routes transparently to dev0d IPC mcp.hub.start when ownMCP=true.
	st, token, err := a.StartMCPLoopbackServer(MCPModeInteractiveWrite)
	if err != nil || !st.Running || token == "" || st.ApproverConnected {
		t.Fatalf("StartMCPLoopbackServer via daemon got st=%+v tokenLen=%d err=%v", st, len(token), err)
	}
	t.Cleanup(func() { _ = a.StopMCPLoopbackServer() })

	// Mutating call MUST fail closed with ErrMCPNoGUIApprover when no GUI approver is attached.
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"service_restart","arguments":{"serviceId":"nginx"}}}`
	req, _ := http.NewRequest(http.MethodPost, st.URL, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /mcp: %v", err)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(buf.String(), ErrMCPNoGUIApprover.Error()) {
		t.Fatalf("expected ErrMCPNoGUIApprover over HTTP /mcp, got %s", buf.String())
	}

	// Verify GetMCPHubStatus routes to daemon.
	liveSt := a.GetMCPHubStatus()
	if !liveSt.Running || liveSt.URL != st.URL {
		t.Fatalf("expected GetMCPHubStatus to mirror daemon hub, got %+v", liveSt)
	}

	// Subscribe to unified Streamable HTTP GET /mcp and verify both MCP notifications arrive with event: message and id:.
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
		t.Fatalf("Notify tools/list_changed got n=%d err=%v", n, err)
	}
	if n, err := hub.Notify(MCPNotifyResourcesUpdated, json.RawMessage(`{"uri":"dev0://topology"}`)); err != nil || n != 1 {
		t.Fatalf("Notify resources/updated got n=%d err=%v", n, err)
	}

	scanner := bufio.NewScanner(sseResp.Body)
	var dataLines []string
	var idLines []string
	deadline := time.Now().Add(2 * time.Second)
	for len(dataLines) < 2 && time.Now().Before(deadline) {
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "id: ") {
			idLines = append(idLines, line)
		} else if strings.HasPrefix(line, "data: ") {
			dataLines = append(dataLines, strings.TrimPrefix(line, "data: "))
		}
	}
	if len(dataLines) != 2 || len(idLines) != 2 || !strings.Contains(dataLines[0], MCPNotifyToolsListChanged) || !strings.Contains(dataLines[1], MCPNotifyResourcesUpdated) {
		t.Fatalf("unexpected SSE notifications: data=%v ids=%v", dataLines, idLines)
	}
}

func TestTerminalModulePersistentPTYMuxAndOverlayEnv(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "8.0.0-test", Endpoint: ep})
	ptyBackend := newFakeAppPTYBackend()
	mux := daemon.NewPTYMux(ptyBackend, srv)
	if err := daemon.RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	wsDir := t.TempDir()
	manifest := `{"schemaVersion":7,"name":"demo","overlays":{"staging":{"env":"staging","safeMode":true}}}`
	if err := os.WriteFile(filepath.Join(wsDir, ".dev0.json"), []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	cfg := config.Defaults(p)
	cfg.ActiveOverlay = "staging"

	var emittedMu sync.Mutex
	var emitted []string
	mod := NewTerminalModule()
	if err := mod.Init(Deps{
		Paths:  p,
		Config: func() config.Config { return cfg },
		EventsEmit: func(name string, payload ...any) {
			if name == "pty:data:persist-1" && len(payload) > 0 {
				if s, ok := payload[0].(string); ok {
					emittedMu.Lock()
					emitted = append(emitted, s)
					emittedMu.Unlock()
				}
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	forceOn := true
	mod.daemonEndpoint = ep
	mod.daemonPTYForce = &forceOn
	defer func() { _ = mod.Close() }()

	if err := mod.api.StartLocalPTYWithShell("persist-1", wsDir, "bash", 120, 32); err != nil {
		t.Fatalf("StartLocalPTYWithShell daemon create: %v", err)
	}
	// Verify overlay env injection reached the daemon PTY backend.
	ptyBackend.mu.Lock()
	envJoined := strings.Join(ptyBackend.envs["persist-1"], "\n")
	ptyBackend.mu.Unlock()
	if !strings.Contains(envJoined, "DEV0_OVERLAY=staging") || !strings.Contains(envJoined, "DEV0_OVERLAY_ENV=staging") || !strings.Contains(envJoined, "DEV0_SAFE_MODE=1") {
		t.Fatalf("expected overlay env vars injected, got:\n%s", envJoined)
	}

	if err := mod.api.WriteLocalPTY("persist-1", "hi"); err != nil {
		t.Fatalf("WriteLocalPTY: %v", err)
	}
	// Close detaches without killing the session inside dev0d.
	mod.api.CloseLocalPTY("persist-1")
	list, err := mod.api.ListDaemonPTYs()
	if err != nil || len(list) != 1 || !list[0].Running || list[0].Overlay != "staging" {
		t.Fatalf("expected daemon PTY still running after CloseLocalPTY detach, got %+v err=%v", list, err)
	}

	// Reattach replays buffered scrollback over pty.stream.
	emittedMu.Lock()
	emitted = nil
	emittedMu.Unlock()
	if err := mod.api.StartLocalPTYWithShell("persist-1", wsDir, "bash", 120, 32); err != nil {
		t.Fatalf("StartLocalPTYWithShell daemon reattach: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	gotReplay := false
	for time.Now().Before(deadline) {
		emittedMu.Lock()
		joined := strings.Join(emitted, "")
		emittedMu.Unlock()
		if strings.Contains(joined, "ack:hi") {
			gotReplay = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !gotReplay {
		t.Fatal("expected scrollback replay 'ack:hi' on reattach")
	}

	// Explicit kill removes the session from dev0d.
	if err := mod.api.KillLocalPTY("persist-1"); err != nil {
		t.Fatalf("KillLocalPTY: %v", err)
	}
	listAfter, err := mod.api.ListDaemonPTYs()
	if err != nil || len(listAfter) != 0 {
		t.Fatalf("expected 0 daemon PTYs after KillLocalPTY, got %+v err=%v", listAfter, err)
	}
}

func TestDaemonBridgeV7IPCv7Helpers(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "8.0.0-test", Endpoint: ep})
	hub := daemon.NewWindowSyncHub()
	broker := daemon.NewDBPoolBroker()
	_ = broker.Upsert(daemon.PoolEntry{ID: "p1", ConnID: "c1", Driver: "sqlite", Label: "Local"})

	if err := daemon.RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterWindowLockHandlers(srv, hub); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterIPCv7Handlers(srv, daemon.IPCv7Deps{Hub: hub, Broker: broker}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	if err := AcquireDaemonWindowLock(ctx, ep, daemon.ConnectionLockEntry{ConnID: "c1", Kind: "db", WindowID: "w1", LeaseTTLSeconds: 10}); err != nil {
		t.Fatalf("AcquireDaemonWindowLock: %v", err)
	}
	hb, err := HeartbeatDaemonWindowLock(ctx, ep, "c1", "w1", 25)
	if err != nil || hb.LeaseTTLSeconds != 25 {
		t.Fatalf("HeartbeatDaemonWindowLock got=%+v err=%v", hb, err)
	}
	locks, err := ListDaemonWindowLocks(ctx, ep)
	if err != nil || len(locks) != 1 || locks[0].WindowID != "w1" {
		t.Fatalf("ListDaemonWindowLocks got=%+v err=%v", locks, err)
	}
	ov := "dev"
	st, _, err := PushDaemonWindowState(ctx, ep, daemon.WindowStatePatch{ActiveOverlay: &ov})
	if err != nil || st.ActiveOverlay != "dev" {
		t.Fatalf("PushDaemonWindowState got=%+v err=%v", st, err)
	}

	pinned, err := PinDaemonDBPoolTx(ctx, ep, "p1", "tx-1")
	if err != nil || pinned.PinnedTxCount != 1 {
		t.Fatalf("PinDaemonDBPoolTx got=%+v err=%v", pinned, err)
	}
	if ok, err := EvictDaemonDBPoolForce(ctx, ep, "p1", false); ok || err == nil {
		t.Fatalf("expected pinned eviction blocked, got ok=%v err=%v", ok, err)
	}
	tel, err := ReportDaemonDBPoolTelemetry(ctx, ep, "p1", 3, 2, 1, 2048)
	if err != nil || tel.TotalQueries != 3 || tel.PinnedTxCount != 1 {
		t.Fatalf("ReportDaemonDBPoolTelemetry got=%+v err=%v", tel, err)
	}
	unpinned, err := UnpinDaemonDBPoolTx(ctx, ep, "p1", "tx-1")
	if err != nil || unpinned.PinnedTxCount != 0 {
		t.Fatalf("UnpinDaemonDBPoolTx got=%+v err=%v", unpinned, err)
	}
	if ok, err := EvictDaemonDBPoolForce(ctx, ep, "p1", false); err != nil || !ok {
		t.Fatalf("expected unpinned eviction success, got ok=%v err=%v", ok, err)
	}
}
