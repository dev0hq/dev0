package daemon

import (
	"context"
	"encoding/json"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestCDCStreamHubCreditsAndRedisInvalidate(t *testing.T) {
	var invalidated atomic.Int64
	hub := NewCDCEventHub(4, func(_ context.Context, ev CDCStreamEvent) error {
		if ev.Table == "users" && ev.Op == "insert" {
			invalidated.Add(1)
		}
		return nil
	})
	srv := NewServer(ServerConfig{Version: "11.0.0-test"})
	if err := RegisterCDCStreamHandler(srv, hub); err != nil {
		t.Fatalf("RegisterCDCStreamHandler: %v", err)
	}

	// Seed one event before opening stream to verify replay + live fanout.
	hub.Publish(context.Background(), CDCStreamEvent{
		SessionID: "s1",
		Engine:    "sqlite",
		Table:     "users",
		Op:        "insert",
		PK:        "1",
		Row:       map[string]any{"name": "alice"},
		Source:    "sqlite_trigger",
		Mode:      "trigger",
	})
	if invalidated.Load() != 1 {
		t.Fatalf("expected Redis invalidation callback invoked once, got %d", invalidated.Load())
	}

	// Open real IPC connection over net.Pipe and subscribe via credit-controlled stream.open.
	cConn, sConn := net.Pipe()
	defer func() { _ = cConn.Close() }()
	defer func() { _ = sConn.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cc := &clientConn{
		conn:          sConn,
		writeTimeout:  2 * time.Second,
		cancel:        cancel,
		streams:       make(map[string]context.CancelFunc),
		streamCredits: make(map[string]*StreamFlowController),
	}
	go srv.handleConn(ctx, cc)

	openReq, err := NewRequest("req-open", "stream.open", map[string]any{
		"streamId":       "cdc-1",
		"method":         CDCStreamMethod,
		"initialCredits": 1,
		"params": map[string]any{
			"sessionId": "s1",
			"replay":    true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := EncodeFrame(cConn, openReq); err != nil {
		t.Fatal(err)
	}

	ack, err := DecodeFrame(cConn)
	if err != nil || ack.Type != FrameTypeResponse || ack.Error != nil {
		t.Fatalf("unexpected stream.open ack: %+v err=%v", ack, err)
	}

	// First chunk (replayed event seq=1) arrives using initialCredit=1.
	chunk1, err := DecodeFrame(cConn)
	if err != nil || chunk1.Type != FrameTypeStream || chunk1.StreamID != "cdc-1" {
		t.Fatalf("unexpected chunk1: %+v err=%v", chunk1, err)
	}
	var env1 CDCStreamChunk
	if err := json.Unmarshal(chunk1.Params, &env1); err != nil {
		t.Fatalf("unmarshal chunk1: %v", err)
	}
	if env1.Topic != CDCEventTopic || env1.Event.PK != "1" {
		t.Fatalf("unexpected chunk1 payload: %+v", env1)
	}

	// Publish a second event; with 0 credits remaining, stream must NOT emit until granted.
	hub.Publish(context.Background(), CDCStreamEvent{
		SessionID: "s1",
		Engine:    "sqlite",
		Table:     "users",
		Op:        "update",
		PK:        "1",
		Row:       map[string]any{"name": "alice2"},
		Source:    "sqlite_trigger",
		Mode:      "trigger",
	})

	creditReq, err := NewRequest("req-cred", "stream.credit", map[string]any{
		"streamId": "cdc-1",
		"credits":  1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := EncodeFrame(cConn, creditReq); err != nil {
		t.Fatal(err)
	}
	// Read credit response and chunk2 (order may vary across goroutines).
	var gotChunk2 bool
	for range 2 {
		f, err := DecodeFrame(cConn)
		if err != nil {
			t.Fatalf("DecodeFrame after credit: %v", err)
		}
		if f.Type == FrameTypeStream {
			var env2 CDCStreamChunk
			if err := json.Unmarshal(f.Params, &env2); err != nil {
				t.Fatalf("unmarshal chunk2: %v", err)
			}
			if env2.Event.Op != "update" || env2.Topic != CDCEventTopic {
				t.Fatalf("unexpected chunk2: %+v", env2)
			}
			gotChunk2 = true
		}
	}
	if !gotChunk2 {
		t.Fatal("expected chunk2 after granting stream credit")
	}

	closeReq, _ := NewRequest("req-close", "stream.close", map[string]any{"streamId": "cdc-1"})
	_ = EncodeFrame(cConn, closeReq)
}
