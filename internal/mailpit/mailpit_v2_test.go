package mailpit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateBaseURLPolicyAndLoopback(t *testing.T) {
	if _, err := validateBaseURL("http://user:pass@127.0.0.1:8025"); err == nil {
		t.Fatal("expected userinfo URL rejected")
	}
	if _, err := validateBaseURL("ftp://127.0.0.1:8025"); err == nil {
		t.Fatal("expected non-http(s) scheme rejected")
	}
	if !IsLoopbackBaseURL("") || !IsLoopbackBaseURL("http://127.0.0.1:8025") || !IsLoopbackBaseURL("http://localhost:8025") || !IsLoopbackBaseURL("http://[::1]:8025") {
		t.Fatal("expected loopback URLs to return true")
	}
	if IsLoopbackBaseURL("https://mailpit.staging.internal:8025") {
		t.Fatal("expected remote host to return false")
	}
}

func TestTagsSearchAndDeleteBySearch(t *testing.T) {
	var lastQuery string
	var deleted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tags":
			_, _ = w.Write([]byte(`["auth","billing"]`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/search":
			lastQuery = r.URL.Query().Get("query")
			_, _ = w.Write([]byte(`{"total":2,"unread":1,"start":0,"messages":[{"ID":"m1","Subject":"Reset"},{"ID":"m2","Subject":"Reset 2"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/search":
			deleted = true
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tags, err := ListTags(srv.URL)
	if err != nil || len(tags) != 2 || tags[0] != "auth" {
		t.Fatalf("unexpected tags: %+v (%v)", tags, err)
	}
	page, err := SearchMessagesByTag(srv.URL, "reset", "auth", 0, 20)
	if err != nil || page.Total != 2 {
		t.Fatalf("SearchMessagesByTag failed: %+v (%v)", page, err)
	}
	if lastQuery != `tag:"auth" reset` {
		t.Fatalf("unexpected query: %q", lastQuery)
	}
	n, err := DeleteBySearch(srv.URL, "reset", false)
	if err != nil || n != 2 || !deleted {
		t.Fatalf("DeleteBySearch failed: n=%d deleted=%v err=%v", n, deleted, err)
	}

	// Remote target without confirmRemote must fail closed without making network call.
	if _, err := DeleteBySearch("https://mailpit.example.com", "reset", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected remote confirmation error, got %v", err)
	}
}

func TestExtractQuickActionsDecodesHTMLEntitiesAndAuditHTML(t *testing.T) {
	htmlBody := `<html lang="en"><head><title>Verify</title></head><body>
		<a href="https://app.test/verify?id=42&amp;token=xyz">Verify</a>
		<a href="#"></a>
		<a href="javascript:alert(1)">Bad</a>
		<a href="vbscript:msgbox(1)">BadVBS</a>
		<a href="data:text/html,<script>alert(1)</script>">BadData</a>
		<img src="http://cdn.example.com/logo.png">
	</body></html>`

	actions := ExtractQuickActions("", htmlBody)
	found := false
	for _, a := range actions {
		if a.Kind == "link" && strings.Contains(a.Value, "id=42&token=xyz") && !strings.Contains(a.Value, "&amp;") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected &amp; decoded in extracted action link, got %+v", actions)
	}

	report := AuditHTML(htmlBody)
	if report.Passed || report.LinkCount != 5 || report.ImageCount != 1 {
		t.Fatalf("unexpected audit report: %+v", report)
	}
	rules := map[string]bool{}
	for _, issue := range report.Issues {
		rules[issue.Rule] = true
	}
	for _, want := range []string{"link-empty-href", "link-empty-label", "link-javascript-scheme", "link-vbscript-scheme", "link-data-html-scheme", "img-missing-alt", "img-insecure-http"} {
		if !rules[want] {
			t.Fatalf("expected audit rule %q in %+v", want, report.Issues)
		}
	}
}

func TestStreamEventsSSEAndPollFallback(t *testing.T) {
	// SSE server test (WebSocket upgrade fails -> falls back to SSE)
	sseSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/events" && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("event: message\ndata: {\"ID\":\"1\"}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			<-r.Context().Done()
			return
		}
		http.NotFound(w, r)
	}))
	defer sseSrv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	evCh := make(chan LiveEvent, 2)
	go func() {
		_ = StreamEvents(ctx, sseSrv.URL, 50*time.Millisecond, func(ev LiveEvent) {
			evCh <- ev
			cancel()
		})
	}()
	select {
	case ev := <-evCh:
		if ev.Source != "sse" || ev.Type != "message" {
			t.Fatalf("unexpected SSE event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE event")
	}

	// Polling fallback test (no WS, no SSE)
	var calls atomic.Int32
	pollSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/messages" {
			n := int(calls.Add(1))
			_ = json.NewEncoder(w).Encode(map[string]any{"total": n, "unread": n, "messages": []any{}})
			return
		}
		http.NotFound(w, r)
	}))
	defer pollSrv.Close()

	pCtx, pCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer pCancel()
	pollCh := make(chan LiveEvent, 2)
	go func() {
		_ = StreamEvents(pCtx, pollSrv.URL, 20*time.Millisecond, func(ev LiveEvent) {
			pollCh <- ev
			pCancel()
		})
	}()
	select {
	case ev := <-pollCh:
		if ev.Source != "poll" || ev.Total < 2 {
			t.Fatalf("unexpected poll event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for poll fallback event")
	}
}
