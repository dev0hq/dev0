package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/httpclient"
	"github.com/dev0hq/dev0/internal/proxy"
)

func TestTrafficProxyRPCMethods(t *testing.T) {
	m := NewHTTPModule()
	if _, err := m.api.StartTrafficProxy("http://127.0.0.1:8000"); err == nil {
		t.Fatal("expected error when http module is not initialized")
	}

	if err := m.Init(Deps{}); err != nil {
		t.Fatalf("init http module: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(m)
		_ = m.Close()
	})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "sid=abc123")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer upstream.Close()

	if _, err := m.api.StartTrafficProxy("http://example.com"); err == nil {
		t.Fatal("expected non-loopback target rejected by StartTrafficProxy")
	}

	st, err := m.api.StartTrafficProxy(upstream.URL)
	if err != nil {
		t.Fatalf("StartTrafficProxy failed: %v", err)
	}
	if !st.Running || !strings.HasPrefix(st.ListenAddr, "127.0.0.1:") {
		t.Fatalf("unexpected proxy status: %+v", st)
	}

	req, err := http.NewRequest(http.MethodGet, "http://"+st.ListenAddr+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer ghp_1234567890abcdef1234567890abcdef1234")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET via traffic proxy failed: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	captured := m.api.ListCapturedTraffic(10)
	if len(captured) != 1 {
		t.Fatalf("expected 1 captured exchange, got %d", len(captured))
	}
	if captured[0].ReqHeaders["Authorization"] != "[REDACTED]" {
		t.Errorf("expected Authorization redacted, got %q", captured[0].ReqHeaders["Authorization"])
	}
	if captured[0].RespHeaders["Set-Cookie"] != "[REDACTED]" {
		t.Errorf("expected Set-Cookie redacted, got %q", captured[0].RespHeaders["Set-Cookie"])
	}
	if m.api.TrafficProxyStatus().Count != 1 {
		t.Errorf("expected status count 1, got %d", m.api.TrafficProxyStatus().Count)
	}

	m.api.ClearCapturedTraffic()
	if got := m.api.ListCapturedTraffic(10); len(got) != 0 {
		t.Fatalf("expected empty list after ClearCapturedTraffic, got %d", len(got))
	}
	if err := m.api.StopTrafficProxy(); err != nil {
		t.Fatalf("StopTrafficProxy failed: %v", err)
	}
	if m.api.TrafficProxyStatus().Running {
		t.Fatal("expected proxy stopped")
	}
}

func TestRecordProxyTapRecordsRedactedAndEmitsEvent(t *testing.T) {
	bus := NewEventBus()
	tapCh := make(chan httpclient.CapturedExchange, 4)
	unsub := Subscribe(bus, "http:traffic-captured", func(ex httpclient.CapturedExchange) {
		tapCh <- ex
	})
	defer unsub()

	emitCh := make(chan string, 4)
	m := NewHTTPModule()
	if err := m.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
		EventsEmit: func(event string, _ ...any) {
			emitCh <- event
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(m)
		_ = m.Close()
	})

	// Verify RecordProxyTap matches proxy.TapFunc signature directly via proxy.Server.SetTap.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "session=secret_cookie_val")
		_, _ = w.Write([]byte(`{"tapped":true}`))
	}))
	defer upstream.Close()

	// Extract upstream port to configure a real proxy.Server route.
	var upPort int
	parts := strings.Split(upstream.Listener.Addr().String(), ":")
	for _, ch := range parts[len(parts)-1] {
		upPort = upPort*10 + int(ch-'0')
	}

	srv, err := proxy.NewServer(proxy.ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes: []proxy.Route{{
			Domain:    "demo.test",
			ProxyPort: upPort,
		}},
	})
	if err != nil {
		t.Fatalf("proxy.NewServer: %v", err)
	}
	srv.SetTap(m.RecordProxyTap)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("proxy Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	req, err := http.NewRequest(http.MethodGet, "http://"+srv.HTTPAddr()+"/api/ping?a=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "demo.test"
	req.Header.Set("Authorization", "Bearer top-secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET via native proxy: %v", err)
	}
	_, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	select {
	case ex := <-tapCh:
		if ex.Method != http.MethodGet || ex.StatusCode != http.StatusOK {
			t.Fatalf("unexpected tapped exchange: %+v", ex)
		}
		if ex.URL != "http://demo.test/api/ping?a=1" {
			t.Fatalf("expected normalized full URL, got %q", ex.URL)
		}
		if ex.ReqHeaders["Authorization"] != "[REDACTED]" {
			t.Fatalf("expected Authorization redacted, got %q", ex.ReqHeaders["Authorization"])
		}
		if ex.RespHeaders["Set-Cookie"] != "[REDACTED]" {
			t.Fatalf("expected Set-Cookie redacted, got %q", ex.RespHeaders["Set-Cookie"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tapped http:traffic-captured on EventBus")
	}

	select {
	case evName := <-emitCh:
		if evName != "http:traffic-captured" {
			t.Fatalf("expected http:traffic-captured, got %q", evName)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tapped EventsEmit")
	}

	list := m.api.ListCapturedTraffic(10)
	if len(list) != 1 || list[0].Host != "demo.test" {
		t.Fatalf("expected 1 tapped exchange stored in TrafficProxy, got %+v", list)
	}
}

func TestConsumeDaemonProxyTapFrame(t *testing.T) {
	bus := NewEventBus()
	tapCh := make(chan httpclient.CapturedExchange, 2)
	unsub := Subscribe(bus, "http:traffic-captured", func(ex httpclient.CapturedExchange) {
		tapCh <- ex
	})
	defer unsub()

	m := NewHTTPModule()
	if err := m.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() {
		stopTrafficProxyForModule(m)
		_ = m.Close()
	})

	if err := m.ConsumeDaemonProxyTapFrame(nil); err == nil {
		t.Fatal("expected error for empty payload")
	}
	if err := m.ConsumeDaemonProxyTapFrame(json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}

	raw, err := json.Marshal(daemon.ProxyTapEvent{
		Method:      http.MethodPost,
		URL:         "/v1/items",
		RouteDomain: "ipc.test",
		StatusCode:  http.StatusCreated,
		DurationMs:  12,
		ReqHeaders: map[string]string{
			"X-Forwarded-Proto": "https",
			"Authorization":     "Bearer secret-should-redact",
		},
		RespHeaders: map[string]string{
			"Set-Cookie": "sid=xyz",
		},
		CapturedAt: time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ConsumeDaemonProxyTapFrame(raw); err != nil {
		t.Fatalf("ConsumeDaemonProxyTapFrame: %v", err)
	}

	select {
	case ex := <-tapCh:
		if ex.URL != "https://ipc.test/v1/items" || ex.StatusCode != http.StatusCreated {
			t.Fatalf("unexpected consumed exchange: %+v", ex)
		}
		if ex.ReqHeaders["Authorization"] != "[REDACTED]" || ex.RespHeaders["Set-Cookie"] != "[REDACTED]" {
			t.Fatalf("expected sensitive headers redacted, got req=%v resp=%v", ex.ReqHeaders, ex.RespHeaders)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for http:traffic-captured from daemon tap frame")
	}
}
