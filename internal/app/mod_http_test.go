package app

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/httpclient"
)

func TestHTTPModuleCloseStopsTrafficProxyAndEmitsEvents(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	bus := NewEventBus()
	trafficCh := make(chan httpclient.CapturedExchange, 4)
	unsubTraffic := Subscribe(bus, "http:traffic-captured", func(ex httpclient.CapturedExchange) {
		trafficCh <- ex
	})
	defer unsubTraffic()

	var (
		mu      sync.Mutex
		emitted []string
	)
	mod := NewHTTPModule()
	if err := mod.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
		EventsEmit: func(event string, _ ...any) {
			mu.Lock()
			emitted = append(emitted, event)
			mu.Unlock()
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}

	st, err := mod.api.StartTrafficProxy(upstream.URL)
	if err != nil {
		t.Fatalf("StartTrafficProxy: %v", err)
	}
	if !st.Running || st.ListenAddr == "" {
		t.Fatalf("expected running traffic proxy, got %+v", st)
	}

	resp, err := http.Get("http://" + st.ListenAddr + "/ping")
	if err != nil {
		t.Fatalf("GET through traffic proxy: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case ex := <-trafficCh:
		if ex.Method != http.MethodGet || ex.StatusCode != http.StatusOK {
			t.Fatalf("unexpected captured exchange: %+v", ex)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for http:traffic-captured EventBus message")
	}

	mu.Lock()
	sawTrafficEmit := false
	for _, ev := range emitted {
		if ev == "http:traffic-captured" {
			sawTrafficEmit = true
		}
	}
	mu.Unlock()
	if !sawTrafficEmit {
		t.Fatalf("expected EventsEmit(http:traffic-captured), got %v", emitted)
	}

	if err := mod.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, loaded := trafficProxies.Load(mod); loaded {
		t.Fatal("expected trafficProxies entry to be deleted on Close")
	}

	conn, dialErr := net.DialTimeout("tcp", st.ListenAddr, 300*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		t.Fatalf("traffic proxy listener %s is still accepting connections after Close()", st.ListenAddr)
	}
}

func TestHTTPModuleWebhookEmitsEventBusAndWailsEvent(t *testing.T) {
	bus := NewEventBus()
	whCh := make(chan httpclient.WebhookEvent, 4)
	unsub := Subscribe(bus, "http:webhook-event", func(ev httpclient.WebhookEvent) {
		whCh <- ev
	})
	defer unsub()

	emitCh := make(chan string, 4)
	mod := NewHTTPModule()
	if err := mod.Init(Deps{
		Bus: bus,
		Log: func(string, string, string) {},
		EventsEmit: func(event string, _ ...any) {
			emitCh <- event
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	// Pick an ephemeral free port on loopback.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	if err := mod.api.StartWebhookCatcher(port); err != nil {
		t.Fatalf("StartWebhookCatcher(%d): %v", port, err)
	}

	resp, err := http.Post("http://127.0.0.1:"+itoa(port)+"/hooks/stripe", "application/json", strings.NewReader(`{"id":"evt_1"}`))
	if err != nil {
		t.Fatalf("POST webhook: %v", err)
	}
	_ = resp.Body.Close()

	select {
	case ev := <-whCh:
		if ev.Method != http.MethodPost || ev.Path != "/hooks/stripe" {
			t.Fatalf("unexpected webhook event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for http:webhook-event EventBus message")
	}

	select {
	case name := <-emitCh:
		if name != "http:webhook-event" {
			t.Fatalf("expected http:webhook-event, got %q", name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for EventsEmit(http:webhook-event)")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
