package daemon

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

func readSSEBlock(t *testing.T, sc *bufio.Scanner) (eventName, eventID, data string) {
	t.Helper()
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			if data != "" || eventName != "" || eventID != "" {
				return
			}
			continue
		}
		if v, ok := strings.CutPrefix(line, "event:"); ok {
			eventName = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "id:"); ok {
			eventID = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(line, "data:"); ok {
			data = strings.TrimSpace(v)
		}
	}
	return
}

func TestMCPHubV4SubscribeReplayAndAcceptQ(t *testing.T) {
	hub := NewMCPHubV3(MCPHubV3Config{
		Owned:   true,
		Mode:    MCPModeReadOnly,
		Backend: &stubMCPBackend{},
	})
	st, token, err := hub.Start(MCPModeReadOnly, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hub.Stop() }()

	// 1. Initialize session.
	initReq, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`))
	initReq.Header.Set("Authorization", "Bearer "+token)
	initReq.Header.Set("Content-Type", "application/json")
	initResp, err := http.DefaultClient.Do(initReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = initResp.Body.Close()
	sessID := initResp.Header.Get(MCPSessionHeader)
	if sessID == "" {
		t.Fatal("missing Mcp-Session-Id header")
	}

	// 2. Accept q= weights choose JSON vs SSE correctly.
	for _, tc := range []struct {
		accept  string
		wantSSE bool
	}{
		{"text/event-stream;q=0.5, application/json;q=0.9", false},
		{"application/json;q=0.4, text/event-stream;q=0.9", true},
		{"text/event-stream;q=0, application/json", false},
	} {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, st.URL, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(MCPSessionHeader, sessID)
		req.Header.Set("Accept", tc.accept)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		gotSSE := strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")
		if gotSSE != tc.wantSSE {
			t.Fatalf("Accept=%q gotSSE=%v want=%v (ct=%q)", tc.accept, gotSSE, tc.wantSSE, resp.Header.Get("Content-Type"))
		}
	}

	// 3. resources/subscribe rejects empty and unknown URIs, accepts known URIs.
	postWithSess := func(body string) string {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, st.URL, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(MCPSessionHeader, sessID)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return string(raw)
	}
	if bad := postWithSess(`{"jsonrpc":"2.0","id":3,"method":"resources/subscribe","params":{"uri":"dev0://does-not-exist"}}`); !strings.Contains(bad, "-32002") {
		t.Fatalf("expected -32002 for unknown resource URI, got %s", bad)
	}
	if ok := postWithSess(`{"jsonrpc":"2.0","id":4,"method":"resources/subscribe","params":{"uri":"dev0://sites"}}`); strings.Contains(ok, `"error"`) {
		t.Fatalf("expected subscribe to dev0://sites to succeed, got %s", ok)
	}

	// 4. Open SSE stream; dev0://services must be filtered out, dev0://sites must arrive with event: message and id:.
	sseCtx, sseCancel := context.WithCancel(context.Background())
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, st.URL, nil)
	sseReq.Header.Set("Authorization", "Bearer "+token)
	sseReq.Header.Set(MCPSessionHeader, sessID)
	sseReq.Header.Set("Accept", "text/event-stream")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := hub.Notify(MCPNotifyResourcesUpdated, json.RawMessage(`{"uri":"dev0://services"}`)); err != nil || n != 0 {
		t.Fatalf("expected unsubscribed dev0://services filtered (n=0), got n=%d err=%v", n, err)
	}
	if n, err := hub.Notify(MCPNotifyResourcesUpdated, json.RawMessage(`{"uri":"dev0://sites"}`)); err != nil || n != 1 {
		t.Fatalf("expected subscribed dev0://sites delivered (n=1), got n=%d err=%v", n, err)
	}
	sc := bufio.NewScanner(sseResp.Body)
	evName, evID, evData := readSSEBlock(t, sc)
	sseCancel()
	_ = sseResp.Body.Close()
	if evName != "message" || evID == "" || !strings.Contains(evData, "dev0://sites") {
		t.Fatalf("unexpected SSE event: name=%q id=%q data=%q", evName, evID, evData)
	}

	// 5. Emit another event while disconnected, then reconnect with Last-Event-ID and verify replay.
	if _, err := hub.Notify(MCPNotifyToolsListChanged, nil); err != nil {
		t.Fatal(err)
	}
	reCtx, reCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer reCancel()
	reReq, _ := http.NewRequestWithContext(reCtx, http.MethodGet, st.URL, nil)
	reReq.Header.Set("Authorization", "Bearer "+token)
	reReq.Header.Set(MCPSessionHeader, sessID)
	reReq.Header.Set("Accept", "text/event-stream")
	reReq.Header.Set("Last-Event-ID", evID)
	reResp, err := http.DefaultClient.Do(reReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reResp.Body.Close() }()
	reSc := bufio.NewScanner(reResp.Body)
	rName, rID, rData := readSSEBlock(t, reSc)
	if rName != "message" || rID == "" || rID == evID || !strings.Contains(rData, MCPNotifyToolsListChanged) {
		t.Fatalf("expected replayed tools/list_changed after %s, got name=%q id=%q data=%q", evID, rName, rID, rData)
	}

	// 6. Unsubscribe stops further dev0://sites deliveries.
	if ok := postWithSess(`{"jsonrpc":"2.0","id":5,"method":"resources/unsubscribe","params":{"uri":"dev0://sites"}}`); strings.Contains(ok, `"error"`) {
		t.Fatalf("expected unsubscribe to succeed, got %s", ok)
	}
	if n, err := hub.Notify(MCPNotifyResourcesUpdated, json.RawMessage(`{"uri":"dev0://sites"}`)); err != nil || n != 0 {
		t.Fatalf("expected 0 deliveries after unsubscribe, got n=%d err=%v", n, err)
	}
}

func TestMCPHubV3HandlersRejectBadHostAndOrigin(t *testing.T) {
	hub := NewMCPHubV3(MCPHubV3Config{Owned: true, Mode: MCPModeReadOnly})
	rpc := hub.rpcHandler("tok")
	events := hub.eventsHandler("tok")

	for _, tc := range []struct {
		name   string
		h      http.Handler
		method string
		host   string
		origin string
	}{
		{"rpc_bad_host", rpc, http.MethodPost, "evil.example.com", ""},
		{"rpc_bad_origin", rpc, http.MethodPost, "127.0.0.1:9999", "https://evil.example.com"},
		{"rpc_null_origin", rpc, http.MethodPost, "127.0.0.1:9999", "null"},
		{"events_bad_host", events, http.MethodGet, "evil.example.com", ""},
		{"events_bad_origin", events, http.MethodGet, "127.0.0.1:9999", "https://evil.example.com"},
		{"events_null_origin", events, http.MethodGet, "127.0.0.1:9999", "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.RemoteAddr = "127.0.0.1:54321"
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			req.Header.Set("Authorization", "Bearer tok")
			rec := httptest.NewRecorder()
			tc.h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("expected 403, got %d (body=%q)", rec.Code, rec.Body.String())
			}
		})
	}
}
