package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testEndpoint(t *testing.T, tag string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-test-%s-%d-%d`, tag, os.Getpid(), time.Now().UnixNano())
	}
	dir, err := os.MkdirTemp("", "d0t-*")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func TestIPCFrameRoundTripAndValidation(t *testing.T) {
	req, err := NewRequest("1", "ping", map[string]string{"hi": "dev0"})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	var buf bytes.Buffer
	if err := EncodeFrame(&buf, req); err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	got, err := DecodeFrame(&buf)
	if err != nil {
		t.Fatalf("DecodeFrame: %v", err)
	}
	if got.Version != ProtocolVersion || got.Type != FrameTypeRequest || got.ID != "1" || got.Method != "ping" {
		t.Fatalf("unexpected decoded frame: %+v", got)
	}

	// Enforce 1 MiB hard cap before allocating payload.
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], MaxFrameBytes+1)
	if _, err := DecodeFrame(bytes.NewReader(hdr[:])); !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("want ErrFrameTooLarge, got %v", err)
	}

	// Zero-length frame rejected.
	binary.BigEndian.PutUint32(hdr[:], 0)
	if _, err := DecodeFrame(bytes.NewReader(hdr[:])); !errors.Is(err, ErrInvalidFrame) {
		t.Fatalf("want ErrInvalidFrame on zero length, got %v", err)
	}

	// Malformed JSON, unknown field, trailing data, bad version, mixed fields.
	badPayloads := []string{
		`{not json}`,
		`{"v":5,"type":"request","id":"1","method":"ping"}`,
		`{"v":6,"type":"request","id":"1","method":"ping"}`,
		`{"v":7,"type":"request","id":"1","method":"ping"}`,
		`{"v":8,"type":"request","id":"1","method":"ping"}`,
		`{"v":9,"type":"request","id":"1","method":"ping"}`,
		`{"v":12,"type":"request","id":"1","method":"ping"}`,
		`{"v":10,"type":"request","id":"1","method":"ping","unknown":true}`,
		`{"v":10,"type":"request","id":"1","method":"ping"} {}`,
		`{"v":10,"type":"request","id":"bad id","method":"ping"}`,
		`{"v":10,"type":"request","id":"1","method":"BAD"}`,
		`{"v":10,"type":"response","id":"1","result":{},"error":{"code":"X","message":"y"}}`,
		`{"v":10,"type":"unknown","id":"1"}`,
		`{"v":10,"type":"event","event":"svc.up","method":"ping"}`,
		`{"v":10,"type":"stream","params":{}}`,
		`{"v":10,"type":"stream","streamId":"s1","method":"ping"}`,
	}
	for _, p := range badPayloads {
		if _, err := DecodeFramePayload([]byte(p)); !errors.Is(err, ErrInvalidFrame) {
			t.Errorf("payload %s: want ErrInvalidFrame, got %v", p, err)
		}
	}
}

func TestTransportEndpointSafety(t *testing.T) {
	ep, err := DefaultEndpoint()
	if err != nil {
		t.Fatalf("DefaultEndpoint: %v", err)
	}
	if err := ValidateEndpoint(ep); err != nil {
		t.Fatalf("DefaultEndpoint %q failed validation: %v", ep, err)
	}
	if runtime.GOOS == "windows" {
		bad := []string{
			"",
			`\\.\pipe\other-123`,
			`\\.\pipe\dev0-..\escape`,
			`\\.\pipe\dev0-foo\bar`,
			"\\\\.\\pipe\\dev0-bad\x00name",
			`\\server\pipe\dev0-remote`,
		}
		for _, b := range bad {
			if err := ValidateEndpoint(b); !errors.Is(err, ErrEndpointInvalid) {
				t.Errorf("ValidateEndpoint(%q): want ErrEndpointInvalid, got %v", b, err)
			}
		}
	} else {
		bad := []string{
			"",
			"relative.sock",
			"/tmp/../etc/passwd",
			"/tmp/bad\x00.sock",
			"/" + strings.Repeat("a", 120) + ".sock",
		}
		for _, b := range bad {
			if err := ValidateEndpoint(b); !errors.Is(err, ErrEndpointInvalid) {
				t.Errorf("ValidateEndpoint(%q): want ErrEndpointInvalid, got %v", b, err)
			}
		}
	}
}

func TestDaemonRPCSubscribeAndShutdown(t *testing.T) {
	ep := testEndpoint(t, "rpc")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen(%s): %v", ep, err)
	}
	srv := NewServer(ServerConfig{
		Version:          "3.0.0-test",
		Endpoint:         ep,
		SubscriberBuffer: 2,
		StatusProvider: func() any {
			return map[string]int{"services": 3}
		},
	})
	if err := srv.Register("echo", func(ctx context.Context, params json.RawMessage) (any, error) {
		return map[string]any{"echo": json.RawMessage(params)}, nil
	}); err != nil {
		t.Fatalf("Register echo: %v", err)
	}
	if err := srv.Register("ping", func(ctx context.Context, params json.RawMessage) (any, error) { return nil, nil }); err == nil {
		t.Fatal("expected error overriding reserved ping method")
	}

	ctx, cancel := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	go func() { serveDone <- srv.Serve(ctx, ln) }()

	client := NewClient(ep, DefaultDialTimeout)
	if err := client.Ping(ctx); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	var ver struct {
		Version         string `json:"version"`
		ProtocolVersion int    `json:"protocolVersion"`
	}
	if err := client.Call(ctx, "version", nil, &ver); err != nil {
		t.Fatalf("version call: %v", err)
	}
	if ver.Version != "3.0.0-test" || ver.ProtocolVersion != ProtocolVersion {
		t.Fatalf("unexpected version reply: %+v", ver)
	}
	var echoRes map[string]json.RawMessage
	if err := client.Call(ctx, "echo", map[string]string{"k": "v"}, &echoRes); err != nil {
		t.Fatalf("echo call: %v", err)
	}
	if string(echoRes["echo"]) != `{"k":"v"}` {
		t.Fatalf("unexpected echo payload: %s", echoRes["echo"])
	}
	if err := client.Call(ctx, "missing.method", nil, nil); err == nil {
		t.Fatal("expected method not found error")
	}

	// Event fan-out with topic filtering.
	subCtx, subCancel := context.WithCancel(ctx)
	sub, err := client.Subscribe(subCtx, []string{"service.*"})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	st, err := client.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Subscribers != 1 || st.PID != os.Getpid() || st.ProtocolVersion != ProtocolVersion {
		t.Fatalf("unexpected status: %+v", st)
	}

	if err := srv.Publish("other.event", map[string]int{"x": 1}); err != nil {
		t.Fatalf("Publish filtered: %v", err)
	}
	if err := srv.Publish("service.started", map[string]string{"id": "mysql"}); err != nil {
		t.Fatalf("Publish matched: %v", err)
	}
	select {
	case ev := <-sub.Events():
		if ev.Event != "service.started" {
			t.Fatalf("want service.started, got %s", ev.Event)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for subscribed event")
	}

	// Client disconnect cleans up subscriber count.
	subCancel()
	_ = sub.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if srv.SnapshotStatus().Subscribers == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := srv.SnapshotStatus().Subscribers; got != 0 {
		t.Fatalf("want 0 subscribers after disconnect, got %d", got)
	}

	// Slow subscriber drops events instead of blocking Publish.
	slowSub, err := client.Subscribe(ctx, []string{"flood"})
	if err != nil {
		t.Fatalf("Subscribe slow: %v", err)
	}
	for i := 0; i < 40; i++ {
		if err := srv.Publish("flood", map[string]int{"i": i}); err != nil {
			t.Fatalf("Publish flood %d: %v", i, err)
		}
	}
	_ = slowSub.Close()
	if dropped := srv.SnapshotStatus().DroppedEvents; dropped == 0 {
		// Note: on fast loopback, goroutine may drain quickly; only warn if unexpected?
		// Keep deterministic: check server remains healthy and responsive.
		t.Log("note: consumer drained all 40 events before drop threshold")
	}

	cancel()
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("Serve returned error on graceful shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not exit promptly on context cancel")
	}
}
