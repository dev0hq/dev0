package httpclient

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTrafficProxyLifecycleAndCapture(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Set-Cookie", "sid=super-secret-cookie; HttpOnly")
		w.Header().Set("X-Echo-Method", r.Method)
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"ok":true,"path":%q,"echoLen":%d}`, r.URL.RequestURI(), len(body))
	}))
	defer upstream.Close()

	redact := func(s string) string {
		return strings.ReplaceAll(s, "my-secret-value", "[REDACTED]")
	}
	tp := NewTrafficProxy(redact)
	recorded := make(chan struct{}, 8)
	tp.SetOnRecord(func(CapturedExchange) {
		select {
		case recorded <- struct{}{}:
		default:
		}
	})
	if err := tp.Start("", upstream.URL); err != nil {
		t.Fatalf("start traffic proxy: %v", err)
	}
	defer func() { _ = tp.Stop() }()

	st := tp.Status()
	if !st.Running || !strings.HasPrefix(st.ListenAddr, "127.0.0.1:") {
		t.Fatalf("unexpected status: %+v", st)
	}
	if err := tp.Start("", upstream.URL); err == nil {
		t.Fatal("expected error starting already-running traffic proxy")
	}

	req, err := http.NewRequest(http.MethodPost, "http://"+st.ListenAddr+"/api/items?a=1", strings.NewReader(`{"note":"my-secret-value"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer top-secret")
	req.Header.Set("Proxy-Authorization", "Basic abc")
	req.Header.Set("Cookie", "session=xyz")
	req.Header.Set("X-API-Key", "k-12345")
	req.Header.Set("X-Custom", "hello my-secret-value")

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request through traffic proxy failed: %v", err)
	}
	respBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || !strings.Contains(string(respBody), `/api/items?a=1`) {
		t.Fatalf("unexpected proxied response: status=%d body=%s", resp.StatusCode, respBody)
	}
	select {
	case <-recorded:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for captured exchange")
	}

	list := tp.List(10)
	if len(list) != 1 {
		t.Fatalf("expected 1 captured exchange, got %d", len(list))
	}
	ex := list[0]
	if ex.Method != http.MethodPost || ex.StatusCode != http.StatusCreated {
		t.Fatalf("unexpected exchange metadata: %+v", ex)
	}
	for _, h := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key"} {
		if ex.ReqHeaders[h] != "[REDACTED]" {
			t.Errorf("expected request header %s redacted, got %q", h, ex.ReqHeaders[h])
		}
	}
	if ex.ReqHeaders["X-Custom"] != "hello [REDACTED]" {
		t.Errorf("expected custom header redacted via helper, got %q", ex.ReqHeaders["X-Custom"])
	}
	if ex.RespHeaders["Set-Cookie"] != "[REDACTED]" {
		t.Errorf("expected Set-Cookie redacted, got %q", ex.RespHeaders["Set-Cookie"])
	}
	if strings.Contains(ex.ReqBody, "my-secret-value") || !strings.Contains(ex.ReqBody, "[REDACTED]") {
		t.Errorf("expected request body redacted, got %q", ex.ReqBody)
	}
	if ex.Truncated {
		t.Errorf("did not expect small exchange to be truncated")
	}

	tp.Clear()
	if got := tp.List(10); len(got) != 0 {
		t.Fatalf("expected empty list after Clear, got %d", len(got))
	}
	if err := tp.Stop(); err != nil {
		t.Fatalf("stop traffic proxy: %v", err)
	}
	if tp.Status().Running {
		t.Fatal("expected Running=false after Stop")
	}
}

func TestTrafficProxySSRFGuards(t *testing.T) {
	tp := NewTrafficProxy(nil)
	// Mock resolver: good.test -> 127.0.0.1, evil.test -> 93.184.216.34, mixed.test -> both
	tp.resolver = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "good.test":
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		case "evil.test":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		case "mixed.test":
			return []net.IPAddr{
				{IP: net.ParseIP("127.0.0.1")},
				{IP: net.ParseIP("169.254.169.254")},
			}, nil
		default:
			return nil, fmt.Errorf("no such host %s", host)
		}
	}

	if _, err := tp.ValidateTrafficTarget(context.Background(), "http://good.test:8000"); err != nil {
		t.Fatalf("expected good.test resolving to loopback to pass: %v", err)
	}
	for _, bad := range []string{
		"http://example.com",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1:8080",
		"http://0.0.0.0:8000",
		"http://evil.test:8000",
		"http://mixed.test:8000",
		"http://missing.test:8000",
		"ftp://127.0.0.1:21",
		"http://",
	} {
		if _, err := tp.ValidateTrafficTarget(context.Background(), bad); err == nil {
			t.Errorf("expected target %q to be rejected", bad)
		}
	}
	if err := tp.Start("0.0.0.0:0", "http://127.0.0.1:8000"); err == nil {
		_ = tp.Stop()
		t.Fatal("expected non-loopback listen address rejected")
	}
}

func TestTrafficProxyForwardModeAndTruncationAndRingCap(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		_, _ = w.Write([]byte(strings.Repeat("r", MaxCapturedBodyBytes+512)))
	}))
	defer upstream.Close()

	tp := NewTrafficProxy(nil)
	recorded := make(chan struct{}, 8)
	tp.SetOnRecord(func(CapturedExchange) {
		select {
		case recorded <- struct{}{}:
		default:
		}
	})
	if err := tp.Start("127.0.0.1:0", upstream.URL); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = tp.Stop() }()

	st := tp.Status()
	// Forward request to external URL must fail closed with 403.
	conn, err := net.Dial("tcp", st.ListenAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(conn, "GET http://example.com/secret HTTP/1.1\r\nHost: example.com\r\nConnection: close\r\n\r\n")
	rawResp, _ := io.ReadAll(conn)
	_ = conn.Close()
	if !strings.Contains(string(rawResp), "403 Forbidden") {
		t.Fatalf("expected 403 for external forward request, got: %s", string(rawResp))
	}

	// CONNECT tunneling must be rejected.
	conn, err = net.Dial("tcp", st.ListenAddr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(conn, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\nConnection: close\r\n\r\n")
	rawResp, _ = io.ReadAll(conn)
	_ = conn.Close()
	if !strings.Contains(string(rawResp), "405 Method Not Allowed") {
		t.Fatalf("expected 405 for CONNECT request, got: %s", string(rawResp))
	}

	// Large request + response body must be truncated at 256 KiB while forwarding completely.
	largeReq := strings.Repeat("q", MaxCapturedBodyBytes+1024)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	defer client.CloseIdleConnections()
	resp, err := client.Post("http://"+st.ListenAddr+"/big", "text/plain", strings.NewReader(largeReq))
	if err != nil {
		t.Fatal(err)
	}
	fullBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if len(fullBody) != MaxCapturedBodyBytes+512 {
		t.Fatalf("expected full proxied response (%d bytes), got %d", MaxCapturedBodyBytes+512, len(fullBody))
	}
	select {
	case <-recorded:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for large captured exchange")
	}
	list := tp.List(1)
	if len(list) != 1 || !list[0].Truncated {
		t.Fatalf("expected truncated=true, got %+v", list)
	}
	if len(list[0].ReqBody) != MaxCapturedBodyBytes || len(list[0].RespBody) != MaxCapturedBodyBytes {
		t.Fatalf("expected bodies capped at %d, got req=%d resp=%d", MaxCapturedBodyBytes, len(list[0].ReqBody), len(list[0].RespBody))
	}

	// Ring buffer cap at 200 exchanges.
	tp.Clear()
	for i := 0; i < MaxCapturedExchanges+25; i++ {
		tp.Record(CapturedExchange{
			Method: http.MethodGet,
			URL:    fmt.Sprintf("http://127.0.0.1:8000/item/%d", i),
			Host:   "127.0.0.1:8000",
		})
	}
	if got := tp.Status().Count; got != MaxCapturedExchanges {
		t.Fatalf("expected ring count capped at %d, got %d", MaxCapturedExchanges, got)
	}
	all := tp.List(0)
	if len(all) != MaxCapturedExchanges || !strings.HasSuffix(all[0].URL, fmt.Sprintf("/item/%d", MaxCapturedExchanges+24)) {
		t.Fatalf("expected newest entry first, got len=%d first=%s", len(all), all[0].URL)
	}
}
