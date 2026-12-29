package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/pty"
)

type fakePTYBackend struct {
	mu      sync.Mutex
	onData  map[string]func([]byte)
	onExit  map[string]func(uint32, error)
	written map[string][]string
	resized map[string][2]int
	closed  map[string]bool
}

func newFakePTYBackend() *fakePTYBackend {
	return &fakePTYBackend{
		onData:  make(map[string]func([]byte)),
		onExit:  make(map[string]func(uint32, error)),
		written: make(map[string][]string),
		resized: make(map[string][2]int),
		closed:  make(map[string]bool),
	}
}

func (f *fakePTYBackend) StartWithShellBytes(id, _, _ string, _ []string, cols, rows int, onData func([]byte), onExit func(uint32, error)) error {
	f.mu.Lock()
	f.onData[id] = onData
	f.onExit[id] = onExit
	f.resized[id] = [2]int{cols, rows}
	f.mu.Unlock()
	return nil
}

func (f *fakePTYBackend) Write(id, data string) error {
	f.mu.Lock()
	f.written[id] = append(f.written[id], data)
	cb := f.onData[id]
	f.mu.Unlock()
	if cb != nil {
		cb([]byte("echo:" + data))
	}
	return nil
}

func (f *fakePTYBackend) Resize(id string, cols, rows int) error {
	f.mu.Lock()
	f.resized[id] = [2]int{cols, rows}
	f.mu.Unlock()
	return nil
}

func (f *fakePTYBackend) Close(id string) {
	f.mu.Lock()
	f.closed[id] = true
	cb := f.onExit[id]
	delete(f.onData, id)
	delete(f.onExit, id)
	f.mu.Unlock()
	if cb != nil {
		cb(0, nil)
	}
}

func (f *fakePTYBackend) CloseAll() {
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

func (f *fakePTYBackend) emit(id string, data []byte) {
	f.mu.Lock()
	cb := f.onData[id]
	f.mu.Unlock()
	if cb != nil {
		cb(data)
	}
}

func TestScrollbackRingCapsAt64KiB(t *testing.T) {
	ring := newScrollbackRing(PTYScrollbackCap)
	chunkA := bytes.Repeat([]byte("A"), 40<<10)
	chunkB := bytes.Repeat([]byte("B"), 40<<10)
	ring.Write(chunkA)
	ring.Write(chunkB)
	if ring.Len() != PTYScrollbackCap {
		t.Fatalf("expected capped len %d, got %d", PTYScrollbackCap, ring.Len())
	}
	snap := ring.Snapshot()
	if len(snap) != PTYScrollbackCap {
		t.Fatalf("expected snapshot len %d, got %d", PTYScrollbackCap, len(snap))
	}
	wantA := PTYScrollbackCap - len(chunkB)
	if !bytes.Equal(snap[:wantA], bytes.Repeat([]byte("A"), wantA)) || !bytes.Equal(snap[wantA:], chunkB) {
		t.Fatal("scrollback ring wrap-around bytes corrupted")
	}
}

func TestIPCV4HelloUpgradeHandoffAndMuxStreaming(t *testing.T) {
	ep := testEndpoint(t, "v4mux")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{
		Version:  "4.0.0",
		Endpoint: ep,
	})
	if err := srv.RegisterStream("count.stream", func(ctx context.Context, raw json.RawMessage, send func(any, bool) error) error {
		var p struct {
			Tag string `json:"tag"`
			N   int    `json:"n"`
		}
		_ = json.Unmarshal(raw, &p)
		for i := 1; i <= p.N; i++ {
			if err := send(map[string]any{"tag": p.Tag, "seq": i}, i == p.N); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("RegisterStream: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := NewClient(ep, time.Second)
	helloOK, err := client.Hello(ctx, HelloParams{
		ClientVersion:         "4.0.0",
		ExpectedVersion:       "4.0.0",
		RequestedCapabilities: []string{"streams", "events", "nonexistent"},
	})
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	if helloOK.ProtocolVersion != ProtocolVersion || helloOK.UpgradeRequired || !helloOK.HandoffReady {
		t.Fatalf("unexpected helloOK: %+v", helloOK)
	}
	if !slices.Contains(helloOK.MatchedCapabilities, "streams") || slices.Contains(helloOK.MatchedCapabilities, "nonexistent") {
		t.Fatalf("unexpected matched capabilities: %+v", helloOK.MatchedCapabilities)
	}

	skew, err := client.CheckUpgradeHandoff(ctx, "4.0.1")
	if err != nil || !skew.UpgradeRequired || !skew.HandoffReady {
		t.Fatalf("expected upgradeRequired=true on version skew, got %+v err=%v", skew, err)
	}

	// Open two concurrent streams over one multiplexed IPC v4 connection.
	muxConn, err := client.DialMux(ctx)
	if err != nil {
		t.Fatalf("DialMux: %v", err)
	}
	defer func() { _ = muxConn.Close() }()

	stA, err := muxConn.OpenStream(ctx, "count.stream", map[string]any{"tag": "A", "n": 3})
	if err != nil {
		t.Fatalf("OpenStream A: %v", err)
	}
	stB, err := muxConn.OpenStream(ctx, "count.stream", map[string]any{"tag": "B", "n": 2})
	if err != nil {
		t.Fatalf("OpenStream B: %v", err)
	}

	collect := func(s *MuxStream) []string {
		var tags []string
		for f := range s.Chunks() {
			var payload struct {
				Tag string `json:"tag"`
				Seq int    `json:"seq"`
			}
			if len(f.Params) > 0 && json.Unmarshal(f.Params, &payload) == nil {
				tags = append(tags, fmt.Sprintf("%s:%d", payload.Tag, payload.Seq))
			}
		}
		return tags
	}
	gotA := collect(stA)
	gotB := collect(stB)
	if !slices.Equal(gotA, []string{"A:1", "A:2", "A:3"}) {
		t.Fatalf("stream A mismatch: %v", gotA)
	}
	if !slices.Equal(gotB, []string{"B:1", "B:2"}) {
		t.Fatalf("stream B mismatch: %v", gotB)
	}

	cancel()
	<-done //nolint:errcheck
}

func TestPTYMuxCreateAttachDetachScrollbackAndKill(t *testing.T) {
	ep := testEndpoint(t, "ptymux")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "4.0.0", Endpoint: ep})
	backend := newFakePTYBackend()
	mux := NewPTYMux(backend, srv)
	if err := RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatalf("RegisterPTYHandlers: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := NewClient(ep, time.Second)
	hello, err := client.Hello(ctx, HelloParams{RequestedCapabilities: []string{"pty"}})
	if err != nil || !slices.Contains(hello.MatchedCapabilities, "pty") {
		t.Fatalf("expected pty capability advertised, got %+v err=%v", hello, err)
	}

	created, err := client.CreatePTY(ctx, PTYCreateParams{ID: "dev-shell", Shell: "bash", Cols: 120, Rows: 32})
	if err != nil || created.ID != "dev-shell" || !created.Running {
		t.Fatalf("CreatePTY: %+v err=%v", created, err)
	}
	backend.emit("dev-shell", []byte("boot-output\n"))

	att, err := client.AttachPTY(ctx, PTYAttachParams{ID: "dev-shell", ClientID: "c1", Cols: 140, Rows: 40})
	if err != nil {
		t.Fatalf("AttachPTY: %v", err)
	}
	decoded, err := base64.StdEncoding.DecodeString(att.ScrollbackBase64)
	if err != nil || string(decoded) != "boot-output\n" {
		t.Fatalf("expected scrollback 'boot-output\\n', got %q err=%v", string(decoded), err)
	}
	if att.Session.AttachedCount != 1 {
		t.Fatalf("expected attachedCount=1, got %d", att.Session.AttachedCount)
	}

	if err := client.WritePTY(ctx, "dev-shell", []byte("ls\n")); err != nil {
		t.Fatalf("WritePTY: %v", err)
	}
	if err := client.ResizePTY(ctx, "dev-shell", 160, 48); err != nil {
		t.Fatalf("ResizePTY: %v", err)
	}

	det, err := client.DetachPTY(ctx, PTYAttachParams{ID: "dev-shell", ClientID: "c1"})
	if err != nil || det.AttachedCount != 0 || !det.Running {
		t.Fatalf("DetachPTY should leave session running: %+v err=%v", det, err)
	}

	list, err := client.ListPTYs(ctx)
	if err != nil || len(list) != 1 || list[0].ID != "dev-shell" || list[0].ScrollbackBytes == 0 {
		t.Fatalf("ListPTYs: %+v err=%v", list, err)
	}

	if err := client.KillPTY(ctx, "dev-shell"); err != nil {
		t.Fatalf("KillPTY: %v", err)
	}
	listAfter, err := client.ListPTYs(ctx)
	if err != nil || len(listAfter) != 0 {
		t.Fatalf("expected 0 PTY sessions after kill, got %+v err=%v", listAfter, err)
	}

	cancel()
	<-done //nolint:errcheck
}

func TestPTYMuxCreateInvalidOverlayUnlocks(t *testing.T) {
	mux := NewPTYMux(newFakePTYBackend(), nil)
	t.Cleanup(mux.CloseAll)

	if _, err := mux.Create(PTYCreateParams{ID: "bad-overlay", Overlay: "dev\x00evil"}); err == nil {
		t.Fatal("expected error for overlay containing control chars")
	}

	done := make(chan error, 1)
	go func() {
		_, err := mux.Create(PTYCreateParams{ID: "good-overlay", Overlay: "dev"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Create after invalid overlay failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deadlock: PTYMux.Create did not unlock mutex on invalid overlay")
	}
}

func TestPTYMuxEnabledGateCapAndExitEvent(t *testing.T) {
	if got := maxMuxPTYs; got != 32 {
		t.Fatalf("maxMuxPTYs=%d, want 32", got)
	}
	if got := pty.MaxSessions; got != 32 {
		t.Fatalf("pty.MaxSessions=%d, want 32", got)
	}
	backend := newFakePTYBackend()
	mux := NewPTYMux(backend, nil)
	t.Cleanup(mux.CloseAll)

	mux.SetEnabled(false)
	if mux.IsEnabled() {
		t.Fatal("expected IsEnabled()=false after SetEnabled(false)")
	}
	if _, err := mux.Create(PTYCreateParams{ID: "blocked"}); !errors.Is(err, ErrPTYMuxDisabled) {
		t.Fatalf("expected ErrPTYMuxDisabled, got %v", err)
	}

	mux.SetEnabled(true)
	if _, err := mux.Create(PTYCreateParams{ID: "exit-code-test"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	backend.mu.Lock()
	exitCB := backend.onExit["exit-code-test"]
	backend.mu.Unlock()
	if exitCB == nil {
		t.Fatal("expected exit callback registered")
	}
	exitCB(42, errors.New("boom"))

	ev, ok := mux.ExitEvent("exit-code-test")
	if !ok || ev.ExitCode != 42 || ev.Error != "boom" {
		t.Fatalf("expected retained exit event {42, boom}, got %+v ok=%v", ev, ok)
	}
	raw, _ := json.Marshal(ev)
	decoded := DecodePTYExitEvent(raw, "exit-code-test")
	if decoded.ExitCode != 42 || decoded.Error != "boom" || decoded.ID != "exit-code-test" {
		t.Fatalf("DecodePTYExitEvent mismatch: %+v", decoded)
	}
	empty := DecodePTYExitEvent(nil, "empty-id")
	if empty.ID != "empty-id" || empty.ExitCode != 0 || empty.Error != "" {
		t.Fatalf("DecodePTYExitEvent empty fallback mismatch: %+v", empty)
	}
}
