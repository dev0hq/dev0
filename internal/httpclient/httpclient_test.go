package httpclient

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendPrettyJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"method":"` + r.Method + `"}`))
	}))
	defer srv.Close()

	resp, err := Send(Request{Method: "POST", URL: srv.URL, Body: "{}"})
	if err != nil || resp.Status != 200 || !strings.Contains(resp.Body, `"method": "POST"`) {
		t.Fatalf("unexpected response: %+v (%v)", resp, err)
	}
}

func TestWebhookServerPortConflictAndLifecycle(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port

	ws := NewWebhookServer()
	if err := ws.Start(port); err == nil {
		ws.Stop()
		t.Fatalf("expected port conflict error on port %d", port)
	}
	if running, _, _ := ws.Status(); running {
		t.Fatal("expected webhook server not marked running after listen failure")
	}

	_ = ln.Close()
	if err := ws.Start(port); err != nil {
		t.Fatalf("expected start to succeed after freeing port: %v", err)
	}
	defer ws.Stop()

	bigBody := strings.Repeat("a", maxWebhookBodyBytes+1024)
	if _, err := Send(Request{Method: "POST", URL: fmt.Sprintf("http://127.0.0.1:%d/hook", port), Body: bigBody}); err != nil {
		t.Fatalf("post webhook: %v", err)
	}
	summaries := ws.ListSummaries()
	if len(summaries) != 1 || summaries[0].Body != "" || summaries[0].Headers != nil {
		t.Fatalf("unexpected summaries: %+v", summaries)
	}
	ev, ok := ws.GetEvent(summaries[0].ID)
	if !ok || !strings.HasSuffix(ev.Body, "... [truncated]") {
		t.Fatalf("expected truncated webhook body, got ok=%v len=%d", ok, len(ev.Body))
	}
	ws.Clear()
	if got := ws.ListSummaries(); len(got) != 0 {
		t.Fatalf("expected empty after Clear, got %+v", got)
	}
}

func TestIsLocalURLAndPortValidationAndReplayHeaderStrip(t *testing.T) {
	ws := NewWebhookServer()
	if err := ws.Start(70000); err == nil {
		ws.Stop()
		t.Fatal("expected port > 65535 rejected")
	}
	if err := ws.Start(-5); err == nil {
		ws.Stop()
		t.Fatal("expected negative port rejected")
	}

	// Substring spoof must NOT count as local.
	var sawAuth, sawCookie, sawConn, sawCustom bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAuth = r.Header.Get("Authorization") != ""
		sawCookie = r.Header.Get("Cookie") != ""
		sawConn = r.Header.Get("X-Proxy-Test") != ""
		sawCustom = r.Header.Get("X-Webhook-Event") == "invoice.paid"
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	if err := ws.Start(0); err != nil {
		t.Fatalf("start default port failed: %v", err)
	}
	defer ws.Stop()
	_, port, _ := ws.Status()

	_, err := Send(Request{
		Method: "POST",
		URL:    fmt.Sprintf("http://127.0.0.1:%d/wh", port),
		Headers: map[string]string{
			"Authorization":   "Bearer secret",
			"Cookie":          "sid=123",
			"X-Webhook-Event": "invoice.paid",
		},
		Body: `{"id":1}`,
	})
	if err != nil {
		t.Fatalf("send webhook: %v", err)
	}
	summaries := ws.ListSummaries()
	if len(summaries) != 1 {
		t.Fatalf("expected 1 webhook event, got %d", len(summaries))
	}
	if _, err := ws.Replay(summaries[0].ID, target.URL); err != nil {
		t.Fatalf("replay: %v", err)
	}
	if sawAuth || sawCookie || sawConn || !sawCustom {
		t.Fatalf("unexpected replayed headers: auth=%v cookie=%v conn=%v custom=%v", sawAuth, sawCookie, sawConn, sawCustom)
	}

	// Redirect from local host to non-local host must fail on localInsecureHTTPClient.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://example.com/hook", http.StatusFound)
	}))
	defer redirSrv.Close()
	if _, err := Send(Request{Method: "GET", URL: redirSrv.URL}); err == nil {
		t.Fatal("expected redirect from local insecure client to non-local host rejected")
	}
}

func TestIsLocalURLStrictHostCheck(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"http://127.0.0.1:8080/a", true},
		{"https://localhost/a", true},
		{"http://[::1]:3000/a", true},
		{"https://myapp.test/api", true},
		{"https://evil.com/?ref=127.0.0.1", false},
		{"https://evil.com/localhost", false},
		{"https://app.test.evil.com/", false},
	}
	for _, tc := range cases {
		u, err := http.NewRequest(http.MethodGet, tc.raw, nil)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.raw, err)
		}
		if got := isLocalURL(u.URL); got != tc.want {
			t.Fatalf("isLocalURL(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestToCurlIncludesAuthAndBody(t *testing.T) {
	curl := ToCurl(Request{
		Method:    "POST",
		URL:       "https://api.example.test/v1/items",
		AuthType:  "bearer",
		AuthToken: "tok123",
		Headers: map[string]string{
			"Content-Type": "application/json",
			"X-Api-Key":    "secret-header-val",
		},
		Body: `{"ok":true}`,
	})
	if curl == "" || curl[0:4] != "curl" {
		t.Fatalf("unexpected curl: %q", curl)
	}
	for _, sub := range []string{"-X POST", "Bearer [REDACTED]", "X-Api-Key: [REDACTED]", "Content-Type: application/json", `{"ok":true}`} {
		if !containsStr(curl, sub) {
			t.Fatalf("expected %q in curl output %q", sub, curl)
		}
	}
	for _, leak := range []string{"tok123", "secret-header-val"} {
		if containsStr(curl, leak) {
			t.Fatalf("secret %q leaked in curl output %q", leak, curl)
		}
	}
	injected := ToCurl(Request{Method: "GET;id", URL: "https://api.example.test"})
	if !containsStr(injected, `'-X' 'GET;ID'`) && !containsStr(injected, `-X 'GET;ID'`) {
		t.Fatalf("expected unsafe method quoted in %q", injected)
	}
}

func TestSendWithTimingsAndMultipart(t *testing.T) {
	var gotField, gotContentType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotContentType = r.Header.Get("Content-Type")
		if err := r.ParseMultipartForm(1 << 20); err == nil {
			gotField = r.FormValue("note")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"saved":true}`))
	}))
	defer srv.Close()

	resp, err := Send(Request{
		Method:    "POST",
		URL:       srv.URL + "/upload",
		Multipart: map[string]string{"note": "hello-world"},
	})
	if err != nil {
		t.Fatalf("Send multipart failed: %v", err)
	}
	if resp.Status != 200 || gotField != "hello-world" || !strings.HasPrefix(gotContentType, "multipart/form-data;") {
		t.Fatalf("unexpected multipart handling: status=%d field=%q ct=%q", resp.Status, gotField, gotContentType)
	}
	if resp.Timings == nil {
		t.Fatal("expected Response.Timings populated")
	}
	if resp.Timings.DNSMs < 0 || resp.Timings.TCPMs < 0 || resp.Timings.TLSMs < 0 || resp.Timings.TTFBMs < 0 || resp.Timings.TransferMs < 0 {
		t.Fatalf("expected non-negative timing values, got %+v", resp.Timings)
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer tlsSrv.Close()
	tlsResp, err := Send(Request{Method: "GET", URL: tlsSrv.URL})
	if err != nil {
		t.Fatalf("Send TLS failed: %v", err)
	}
	if tlsResp.Timings == nil || tlsResp.Timings.TLSMs < 0 {
		t.Fatalf("expected TLS timing breakdown, got %+v", tlsResp.Timings)
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || (len(sub) > 0 && findSub(s, sub)))
}

func findSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
