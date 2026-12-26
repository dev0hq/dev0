package httpclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestValidateRealtimeURL(t *testing.T) {
	if _, err := ValidateRealtimeURL("ws://127.0.0.1:8080/ws", true); err != nil {
		t.Fatalf("expected valid ws URL: %v", err)
	}
	if _, err := ValidateRealtimeURL("ws://127.0.0.1:8080/sse", false); err == nil {
		t.Fatalf("expected SSE to reject ws:// scheme")
	}
	if _, err := ValidateRealtimeURL("file:///etc/passwd", true); err == nil {
		t.Fatalf("expected file:// rejected")
	}
}

func TestDialWebSocketEcho(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = c.CloseNow() }()
		typ, data, err := c.Read(r.Context())
		if err != nil {
			return
		}
		_ = c.Write(r.Context(), typ, append([]byte("echo:"), data...))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	conn, err := DialWebSocket(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("DialWebSocket: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	if err := conn.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	_, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if string(msg) != "echo:ping" {
		t.Fatalf("unexpected echo: %q", string(msg))
	}
}

func TestStreamSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "id: 1\nevent: tick\ndata: hello\ndata: world\n\n")
	}))
	defer srv.Close()

	var frames []StreamFrame
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := StreamSSE(ctx, srv.URL, nil, func(f StreamFrame) {
		frames = append(frames, f)
	}); err != nil {
		t.Fatalf("StreamSSE: %v", err)
	}
	if len(frames) < 2 || frames[1].Event != "tick" || frames[1].Data != "hello\nworld" || frames[1].ID != "1" {
		t.Fatalf("unexpected SSE frames: %+v", frames)
	}
}

func TestSendAndIntrospectGraphQL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"__schema":{"types":[{"name":"Query","kind":"OBJECT","fields":[{"name":"health"}]},{"name":"__Schema","kind":"OBJECT","fields":[]}]}}}`))
	}))
	defer srv.Close()

	types, err := IntrospectGraphQL(srv.URL, nil)
	if err != nil {
		t.Fatalf("IntrospectGraphQL: %v", err)
	}
	if len(types) != 1 || types[0].Name != "Query" || len(types[0].Fields) != 1 || types[0].Fields[0] != "health" {
		t.Fatalf("unexpected introspection result: %+v", types)
	}
}

func TestLocalAwareDialContextKeepsSSRFStrict(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, blocked := range []string{"169.254.169.254:80", "10.0.0.1:443"} {
		host := strings.Split(blocked, ":")[0]
		dial := newLocalAwareDialContext(host, time.Second, time.Second)
		if conn, err := dial(ctx, "tcp", blocked); err == nil {
			_ = conn.Close()
			t.Fatalf("expected SSRF block for %s", blocked)
		}
	}
	// Non-.test hostname targeting loopback IP literal must also be blocked.
	dial := newLocalAwareDialContext("example.com", time.Second, time.Second)
	if conn, err := dial(ctx, "tcp", "127.0.0.1:80"); err == nil {
		_ = conn.Close()
		t.Fatal("expected non-local host blocked from dialing loopback IP")
	}
}
