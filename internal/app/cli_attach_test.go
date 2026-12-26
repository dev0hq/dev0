package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

type testPTYBackend struct {
	mu     sync.Mutex
	onData map[string]func([]byte)
	onExit map[string]func(uint32, error)
}

func (b *testPTYBackend) StartWithShellBytes(id, _, _ string, _ []string, _, _ int, onData func([]byte), onExit func(uint32, error)) error {
	b.mu.Lock()
	if b.onData == nil {
		b.onData = make(map[string]func([]byte))
		b.onExit = make(map[string]func(uint32, error))
	}
	b.onData[id] = onData
	b.onExit[id] = onExit
	b.mu.Unlock()
	onData([]byte("banner\n"))
	return nil
}

func (b *testPTYBackend) Write(id, data string) error {
	b.mu.Lock()
	cb := b.onData[id]
	b.mu.Unlock()
	if cb != nil {
		cb([]byte("got:" + data))
	}
	return nil
}

func (b *testPTYBackend) Resize(string, int, int) error { return nil }
func (b *testPTYBackend) Close(id string) {
	b.mu.Lock()
	cb := b.onExit[id]
	delete(b.onData, id)
	delete(b.onExit, id)
	b.mu.Unlock()
	if cb != nil {
		cb(0, nil)
	}
}
func (b *testPTYBackend) CloseAll() {}

func testAttachEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-attach-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	dir, err := os.MkdirTemp("", "d0att-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func TestAttachPTYSessionReplaysScrollbackAndDetachesCleanly(t *testing.T) {
	ep := testAttachEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: AppVersion, Endpoint: ep})
	mux := daemon.NewPTYMux(&testPTYBackend{}, srv)
	if err := daemon.RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatalf("RegisterPTYHandlers: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := daemon.NewClient(ep, time.Second)
	if _, err := client.CreatePTY(ctx, daemon.PTYCreateParams{ID: "work-1"}); err != nil {
		t.Fatalf("CreatePTY: %v", err)
	}

	var stdout bytes.Buffer
	stdin := strings.NewReader("pwd\n")
	attCtx, attCancel := context.WithTimeout(ctx, 2*time.Second)
	defer attCancel()
	summary, err := AttachPTYSession(attCtx, ep, "work-1", stdin, &stdout)
	if err != nil {
		t.Fatalf("AttachPTYSession: %v", err)
	}
	if !summary.Detached || summary.SessionID != "work-1" {
		t.Fatalf("unexpected attach summary: %+v", summary)
	}
	if !strings.Contains(stdout.String(), "banner\n") {
		t.Fatalf("expected replayed scrollback banner, got %q", stdout.String())
	}

	// Session must still be running in dev0d with 0 attached clients after detach.
	sessions, err := client.ListPTYs(ctx)
	if err != nil || len(sessions) != 1 || !sessions[0].Running || sessions[0].AttachedCount != 0 {
		t.Fatalf("expected detached running session, got %+v err=%v", sessions, err)
	}

	cancel()
	<-done //nolint:errcheck
}

func TestInProcessModeBypassesDaemonAndDistinguishesQuitModes(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	db, err := store.Open(paths.Database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Default mode has Daemon.Enabled=true -> IsDaemonModeActive() is true.
	aDaemon, err := newAppWithDepsOptions(paths, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: false})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { aDaemon.host.CloseAll() })
	if aDaemon.IsInProcessMode() || !aDaemon.IsDaemonModeActive() {
		t.Fatalf("expected daemon mode active by default: inProcess=%v daemonActive=%v", aDaemon.IsInProcessMode(), aDaemon.IsDaemonModeActive())
	}

	aDaemon.QuitGUIOnly()
	if !aDaemon.quitting.Load() || aDaemon.stopStackOnQuit.Load() {
		t.Fatalf("QuitGUIOnly should set quitting=true and stopStackOnQuit=false")
	}
	aDaemon.QuitAndStopStack()
	if !aDaemon.quitting.Load() || !aDaemon.stopStackOnQuit.Load() {
		t.Fatalf("QuitAndStopStack should set quitting=true and stopStackOnQuit=true")
	}

	// --in-process bypasses daemon cleanly.
	aInProc, err := newAppWithDepsOptions(paths, cfg, db, newMemSecrets(), nil, AppOptions{InProcess: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { aInProc.host.CloseAll() })
	if !aInProc.IsInProcessMode() || aInProc.IsDaemonModeActive() {
		t.Fatalf("expected --in-process to bypass daemon: inProcess=%v daemonActive=%v", aInProc.IsInProcessMode(), aInProc.IsDaemonModeActive())
	}
	if _, ok, err := aInProc.RunCLI("attach", []string{"--list"}); !ok || err == nil {
		t.Fatalf("expected attach CLI to reject --in-process mode cleanly, got ok=%v err=%v", ok, err)
	}
}

func TestAttachPTYSessionStreamsOutputAndCapturesExit(t *testing.T) {
	ep := testAttachEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: AppVersion, Endpoint: ep})
	backend := &testPTYBackend{}
	mux := daemon.NewPTYMux(backend, srv)
	if err := daemon.RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatalf("RegisterPTYHandlers: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := daemon.NewClient(ep, time.Second)
	if _, err := client.CreatePTY(ctx, daemon.PTYCreateParams{ID: "stream-1"}); err != nil {
		t.Fatalf("CreatePTY: %v", err)
	}

	var stdout bytes.Buffer
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	errCh := make(chan error, 1)
	sumCh := make(chan AttachSummary, 1)
	go func() {
		sum, aErr := AttachPTYSession(ctx, ep, "stream-1", pr, &stdout)
		sumCh <- sum
		errCh <- aErr
	}()

	time.Sleep(100 * time.Millisecond)
	_, _ = pw.Write([]byte("echo-me\n"))
	time.Sleep(150 * time.Millisecond)
	backend.Close("stream-1")

	select {
	case aErr := <-errCh:
		if aErr != nil {
			t.Fatalf("AttachPTYSession: %v", aErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for AttachPTYSession to exit on PTY close")
	}
	sum := <-sumCh
	if !sum.Exited {
		t.Fatalf("expected Exited=true on PTY close, got %+v", sum)
	}
	out := stdout.String()
	if !strings.Contains(out, "banner\n") || !strings.Contains(out, "got:echo-me\n") {
		t.Fatalf("expected scrollback and live pty.stream echo, got %q", out)
	}

	cancel()
	<-done //nolint:errcheck
}
