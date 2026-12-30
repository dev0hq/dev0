package mcpcore

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamableHTTPHandlerSessionsAuthAndReplay(t *testing.T) {
	sessions := NewSessionStore(5*time.Minute, 16)
	replay := NewSSEReplayRing(16)
	resSubs := NewResourceSubTracker()
	sessions.SetOnDelete(resSubs.DeleteSession)

	var denied []string
	chMap := make(map[string]chan Notification)

	handler := StreamableHTTPHandler(StreamableHTTPConfig{
		Token:    "secret-tok",
		Sessions: sessions,
		Replay:   replay,
		ResSubs:  resSubs,
		OnAuthDenied: func(reason string) {
			denied = append(denied, reason)
		},
		ProcessFrame: func(_ context.Context, body []byte, _ string, sessID string) (any, bool, int) {
			var req struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				return map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "parse error"}}, false, http.StatusBadRequest
			}
			if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
				return nil, true, 0
			}
			return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"session": sessID, "method": req.Method}}, false, http.StatusOK
		},
		Subscribe: func(sessionID string) (string, <-chan Notification, func(), error) {
			key, stateless := resSubs.ResolveConnKey(sessionID)
			ch := make(chan Notification, 8)
			chMap[key] = ch
			return key, ch, func() {
				delete(chMap, key)
				close(ch)
				if stateless {
					resSubs.DeleteSession(key)
				}
			}, nil
		},
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()

	// 1. Unauthorized fails closed and invokes OnAuthDenied.
	unauthReq, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized || len(denied) != 1 {
		t.Fatalf("expected 401 + OnAuthDenied, got status=%d denied=%v", unauthResp.StatusCode, denied)
	}

	// 2. Host/Origin defense rejects non-loopback Host.
	badHost, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	badHost.Host = "evil.example"
	badHost.Header.Set("Authorization", "Bearer secret-tok")
	badHostResp, err := http.DefaultClient.Do(badHost)
	if err != nil {
		t.Fatal(err)
	}
	_ = badHostResp.Body.Close()
	if badHostResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback Host, got %d", badHostResp.StatusCode)
	}

	// 3. Initialize creates session and returns Mcp-Session-Id.
	initReq, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`))
	initReq.Header.Set("Authorization", "Bearer secret-tok")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(initResp.Body)
	_ = initResp.Body.Close()
	sessID := initResp.Header.Get(SessionHeader)
	if initResp.StatusCode != http.StatusOK || sessID == "" {
		t.Fatalf("expected 200 + session header, got status=%d sess=%q", initResp.StatusCode, sessID)
	}

	// 4. Notification returns 202 Accepted.
	nReq, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	nReq.Header.Set("Authorization", "Bearer secret-tok")
	nReq.Header.Set(SessionHeader, sessID)
	nResp, err := http.DefaultClient.Do(nReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = nResp.Body.Close()
	if nResp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 for notification, got %d", nResp.StatusCode)
	}

	// 5. POST with Accept: text/event-stream responds as SSE message frame.
	ssePost, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
	ssePost.Header.Set("Authorization", "Bearer secret-tok")
	ssePost.Header.Set(SessionHeader, sessID)
	ssePost.Header.Set("Accept", "text/event-stream")
	ssePostResp, err := http.DefaultClient.Do(ssePost)
	if err != nil {
		t.Fatal(err)
	}
	rawSSE, _ := io.ReadAll(ssePostResp.Body)
	_ = ssePostResp.Body.Close()
	if !strings.Contains(ssePostResp.Header.Get("Content-Type"), "text/event-stream") || !strings.Contains(string(rawSSE), "event: message") {
		t.Fatalf("expected SSE response frame, ct=%q body=%s", ssePostResp.Header.Get("Content-Type"), string(rawSSE))
	}

	// 6. GET /mcp replays events after Last-Event-ID respecting per-session subscription filter.
	if err := resSubs.Subscribe(sessID, "dev0://sites"); err != nil {
		t.Fatal(err)
	}
	replay.Append("message", []byte(`{"jsonrpc":"2.0","method":"notifications/resources/updated","params":{"uri":"dev0://services"}}`))
	replay.Append("message", []byte(`{"jsonrpc":"2.0","method":"notifications/resources/updated","params":{"uri":"dev0://sites"}}`))

	getCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	getReq, _ := http.NewRequestWithContext(getCtx, http.MethodGet, srv.URL, nil)
	getReq.Header.Set("Authorization", "Bearer secret-tok")
	getReq.Header.Set(SessionHeader, sessID)
	getReq.Header.Set("Accept", "text/event-stream")
	getReq.Header.Set("Last-Event-ID", "0")
	getResp, err := http.DefaultClient.Do(getReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = getResp.Body.Close() }()
	sc := bufio.NewScanner(getResp.Body)
	var block []string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			if len(block) > 0 {
				break
			}
			continue
		}
		block = append(block, line)
	}
	joined := strings.Join(block, "\n")
	if !strings.Contains(joined, "dev0://sites") || strings.Contains(joined, "dev0://services") {
		t.Fatalf("expected only subscribed dev0://sites replayed, got %q", joined)
	}

	// 7. DELETE /mcp terminates session and cleans subscriptions.
	delReq, _ := http.NewRequest(http.MethodDelete, srv.URL, nil)
	delReq.Header.Set("Authorization", "Bearer secret-tok")
	delReq.Header.Set(SessionHeader, sessID)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 on DELETE, got %d", delResp.StatusCode)
	}
	if resSubs.SessionCount() != 0 {
		t.Fatalf("expected subscriptions cleaned up on session delete, got %d", resSubs.SessionCount())
	}
}
