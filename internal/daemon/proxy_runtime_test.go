package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/proxy"
)

func reserveFreeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestProxyTapRingNonBlockingDropCounting(t *testing.T) {
	// Ring-only mode: overflowing capacity drops oldest entries and increments Dropped().
	ring := NewProxyTapRing(3, nil)
	defer ring.Close()
	for i := 1; i <= 5; i++ {
		ok := ring.Push(ProxyTapEvent{Method: "GET", URL: fmt.Sprintf("/%d", i)})
		if i <= 3 && !ok {
			t.Fatalf("expected push %d to succeed without drop", i)
		}
		if i > 3 && ok {
			t.Fatalf("expected push %d to report drop when ring full", i)
		}
	}
	if ring.Dropped() != 2 || ring.Len() != 3 || ring.Cap() != 3 {
		t.Fatalf("unexpected ring stats: dropped=%d len=%d cap=%d", ring.Dropped(), ring.Len(), ring.Cap())
	}
	recent := ring.Recent(2)
	if len(recent) != 2 || recent[0].URL != "/5" || recent[1].URL != "/4" {
		t.Fatalf("expected newest-first [/5, /4], got %+v", recent)
	}

	// Fan-out mode with blocked publisher: Push must never block and must count drops.
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	fan := NewProxyTapRing(2, func(_ string, _ any) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-block
		return nil
	})
	// Fill worker + buffered channel (1 in-flight + 2 buffered = 3 accepted before drops).
	fan.Push(ProxyTapEvent{URL: "/in-flight"})
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("publisher worker did not start")
	}
	fan.Push(ProxyTapEvent{URL: "/buf-1"})
	fan.Push(ProxyTapEvent{URL: "/buf-2"})

	done := make(chan struct{})
	go func() {
		for i := 0; i < 5; i++ {
			fan.Push(ProxyTapEvent{URL: fmt.Sprintf("/drop-%d", i)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Push blocked under publisher backpressure")
	}
	if fan.Dropped() != 5 {
		t.Fatalf("expected 5 dropped events under backpressure, got %d", fan.Dropped())
	}
	close(block)
	fan.Close()

	// Concurrent Push after Close must never panic and must count as dropped.
	if fan.Push(ProxyTapEvent{URL: "/after-close"}) {
		t.Fatal("expected Push after Close to return false")
	}
	if fan.Dropped() != 6 {
		t.Fatalf("expected dropped=6 after closed push, got %d", fan.Dropped())
	}
}

func TestLiveProxyHooksStartReloadFallbackAndIPCTap(t *testing.T) {
	baseDir := t.TempDir()
	siteA := filepath.Join(baseDir, "alpha")
	siteB := filepath.Join(baseDir, "beta")
	if err := os.MkdirAll(siteA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteA, "index.html"), []byte("daemon-alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(siteB, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteB, "index.html"), []byte("daemon-beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	httpPort := reserveFreeLoopbackPort(t)
	httpsPort := reserveFreeLoopbackPort(t)

	// Force HTTPS bind failure to verify HTTP-only fallback inside dev0d runtime hooks.
	busyHTTPS, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", httpsPort))
	if err != nil {
		t.Fatalf("occupy https port: %v", err)
	}
	defer func() { _ = busyHTTPS.Close() }()

	paths, _ := config.ResolvePaths(filepath.Join(baseDir, "cfg"))
	cfg := config.Defaults(paths)
	cfg.Proxy.HTTPPort = httpPort
	cfg.Proxy.HTTPSPort = httpsPort
	cfg.Proxy.TrafficCapture = true

	var curCfg atomic.Pointer[config.Config]
	curCfg.Store(&cfg)

	var routesMu sync.Mutex
	routes := []proxy.Route{{Domain: "alpha.test", DocRoot: siteA, Runtime: "static"}}

	ep := testEndpoint(t, "proxy-live")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "7.1.0-test", Endpoint: ep})

	hooks := NewLiveProxyHooks(LiveProxyConfig{
		LoadConfig: func() (config.Config, error) { return *curCfg.Load(), nil },
		LoadRoutes: func(_ config.Config) ([]proxy.Route, error) {
			routesMu.Lock()
			defer routesMu.Unlock()
			cp := make([]proxy.Route, len(routes))
			copy(cp, routes)
			return cp, nil
		},
		Publish:     srv.Publish,
		Log:         func(_, _ string) {},
		TapRingSize: 16,
	})
	defer func() { _ = hooks.Close() }()

	owner := NewProxyOwner(true, hooks)
	if err := RegisterIPCv6Handlers(srv, IPCv6Deps{Proxy: owner}); err != nil {
		t.Fatalf("RegisterIPCv6Handlers: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() {
		cancel()
		<-done //nolint:errcheck
	}()

	client := NewClient(ep, DefaultDialTimeout)
	sub, err := client.Subscribe(ctx, []string{EventProxyTap})
	if err != nil {
		t.Fatalf("Subscribe proxy:tap: %v", err)
	}
	defer func() { _ = sub.Close() }()

	// Initial reload starts the live proxy with HTTP-only fallback and FastCGIKeepAlive=true.
	var st ProxyOwnerStatus
	if err := client.Call(ctx, "proxy.reload", nil, &st); err != nil {
		t.Fatalf("proxy.reload start: %v", err)
	}
	if !st.Running || !st.Owned || !st.FastCGIKeepAlive || !st.HTTPOnlyFallback {
		t.Fatalf("unexpected initial proxy status: %+v", st)
	}
	if st.HTTPPort != httpPort || st.HTTPSPort != 0 || st.Routes != 1 {
		t.Fatalf("unexpected ports/routes: %+v", st)
	}

	// Send a request with a sensitive header and verify redacted IPC proxy:tap fan-out.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	req.Host = "alpha.test"
	req.Header.Set("Authorization", "Bearer super-secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET alpha.test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "daemon-alpha" {
		t.Fatalf("alpha.test resp: code=%d body=%q", resp.StatusCode, string(body))
	}

	select {
	case frame := <-sub.Events():
		if frame.Event != EventProxyTap {
			t.Fatalf("expected event %q, got %q", EventProxyTap, frame.Event)
		}
		var ev ProxyTapEvent
		if err := json.Unmarshal(frame.Params, &ev); err != nil {
			t.Fatalf("decode proxy:tap payload: %v", err)
		}
		if ev.RouteDomain != "alpha.test" || ev.StatusCode != http.StatusOK {
			t.Fatalf("unexpected proxy:tap event: %+v", ev)
		}
		if ev.ReqHeaders["Authorization"] != "[REDACTED]" {
			t.Fatalf("expected Authorization redacted over IPC, got %q", ev.ReqHeaders["Authorization"])
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for proxy:tap IPC event")
	}

	// Add route beta.test and hot-reload without stopping HTTP listener.
	routesMu.Lock()
	routes = append(routes, proxy.Route{Domain: "beta.test", DocRoot: siteB, Runtime: "static"})
	routesMu.Unlock()

	if err := client.Call(ctx, "proxy.reload", nil, &st); err != nil {
		t.Fatalf("proxy.reload hot-swap: %v", err)
	}
	if st.Routes != 2 || st.ReloadCount != 2 || !st.HTTPOnlyFallback {
		t.Fatalf("unexpected status after reload: %+v", st)
	}

	reqB, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	reqB.Host = "beta.test"
	respB, err := http.DefaultClient.Do(reqB)
	if err != nil {
		t.Fatalf("GET beta.test: %v", err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	if respB.StatusCode != http.StatusOK || string(bodyB) != "daemon-beta" {
		t.Fatalf("beta.test resp: code=%d body=%q", respB.StatusCode, string(bodyB))
	}

	// Check proxy.status exposes droppedTapEvents cleanly.
	var stat ProxyOwnerStatus
	if err := client.Call(ctx, "proxy.status", nil, &stat); err != nil {
		t.Fatalf("proxy.status: %v", err)
	}
	if stat.DroppedTapEvents != 0 || !stat.Running {
		t.Fatalf("unexpected proxy.status: %+v", stat)
	}

	// Oversized tap body must be capped at maxProxyTapBodyBytes with Truncated=true.
	big := make([]byte, maxProxyTapBodyBytes+1024)
	for i := range big {
		big[i] = 'a'
	}
	tapEv := ProxyTapEventFromTap(proxy.TapEvent{
		Method:   "POST",
		URL:      "/upload",
		Host:     "alpha.test",
		ReqBody:  big,
		RespBody: big,
		ReqHeaders: http.Header{
			"Cookie": []string{"sid=secret"},
		},
	})
	if !tapEv.Truncated || len(tapEv.ReqBody) != maxProxyTapBodyBytes || len(tapEv.RespBody) != maxProxyTapBodyBytes {
		t.Fatalf("expected oversized bodies capped with Truncated=true, got trunc=%v req=%d resp=%d", tapEv.Truncated, len(tapEv.ReqBody), len(tapEv.RespBody))
	}
	if tapEv.ReqHeaders["Cookie"] != "[REDACTED]" {
		t.Fatalf("expected Cookie redacted, got %q", tapEv.ReqHeaders["Cookie"])
	}

	if err := hooks.Stop(ctx); err != nil {
		t.Fatalf("hooks.Stop: %v", err)
	}
	if after := hooks.Status(); after.Running || strings.TrimSpace(after.Engine) != "native" {
		t.Fatalf("expected stopped status after hooks.Stop, got %+v", after)
	}
}

func TestProxyTapRedactsQueryAndBodies(t *testing.T) {
	ev := ProxyTapEventFromTap(proxy.TapEvent{
		Method:   "POST",
		URL:      "/api/login?access_token=tok123&api_key=key456&page=2&note=hello",
		Host:     "api.test",
		ReqBody:  []byte(`{"password":"super-secret-value","user":"alice"}`),
		RespBody: []byte(`Authorization: Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U`),
	})
	if strings.Contains(ev.URL, "tok123") || strings.Contains(ev.URL, "key456") {
		t.Fatalf("expected query secrets redacted in URL, got %q", ev.URL)
	}
	if !strings.Contains(ev.URL, "page=2") {
		t.Fatalf("expected non-sensitive query param preserved, got %q", ev.URL)
	}
	if strings.Contains(ev.ReqBody, "super-secret-value") || !strings.Contains(ev.ReqBody, "[REDACTED]") {
		t.Fatalf("expected ReqBody secret redacted, got %q", ev.ReqBody)
	}
	if strings.Contains(ev.RespBody, "dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U") || !strings.Contains(ev.RespBody, "[REDACTED]") {
		t.Fatalf("expected RespBody bearer JWT redacted, got %q", ev.RespBody)
	}
}

func TestLiveProxyHooksValidateBeforeStopAndHTTPSRetry(t *testing.T) {
	docRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(docRoot, "index.html"), []byte("still-alive"), 0o644); err != nil {
		t.Fatal(err)
	}
	httpPort := reserveFreeLoopbackPort(t)
	busyHTTPS, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpsPort := busyHTTPS.Addr().(*net.TCPAddr).Port

	var mu sync.Mutex
	paths, _ := config.ResolvePaths(t.TempDir())
	cfg := config.Defaults(paths)
	cfg.Proxy.HTTPPort = httpPort
	cfg.Proxy.HTTPSPort = httpsPort
	routes := []proxy.Route{{Domain: "live.test", DocRoot: docRoot, Runtime: "static"}}

	hooks := NewLiveProxyHooks(LiveProxyConfig{
		LoadConfig: func() (config.Config, error) {
			mu.Lock()
			defer mu.Unlock()
			return cfg, nil
		},
		LoadRoutes: func(config.Config) ([]proxy.Route, error) {
			mu.Lock()
			defer mu.Unlock()
			return append([]proxy.Route(nil), routes...), nil
		},
	})
	defer func() { _ = hooks.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Initial start falls back to HTTP-only because busyHTTPS holds the HTTPS port.
	st, err := hooks.Start(ctx)
	if err != nil || !st.Running || !st.HTTPOnlyFallback {
		t.Fatalf("expected HTTP-only fallback start, got st=%+v err=%v", st, err)
	}

	// Reload with invalid route/config change (e.g. FastCGIKeepAlive toggled + bad route) must NOT drop live listener.
	mu.Lock()
	cfg.Proxy.FastCGIKeepAlive = false
	routes = []proxy.Route{{Domain: "bad domain with spaces"}}
	mu.Unlock()
	if _, err := hooks.Reload(ctx); err == nil {
		t.Fatal("expected Reload to reject invalid route")
	}
	if after := hooks.Status(); !after.Running {
		t.Fatalf("expected live listener preserved after invalid Reload, got %+v", after)
	}

	// Restore valid routes, release HTTPS port, and reload -> must recover HTTPS listener.
	mu.Lock()
	cfg.Proxy.FastCGIKeepAlive = true
	routes = []proxy.Route{{Domain: "live.test", DocRoot: docRoot, Runtime: "static"}}
	mu.Unlock()
	_ = busyHTTPS.Close()

	st2, err := hooks.Reload(ctx)
	if err != nil || !st2.Running || st2.HTTPOnlyFallback || st2.HTTPSPort != httpsPort {
		t.Fatalf("expected HTTPS retry to recover port %d, got st=%+v err=%v", httpsPort, st2, err)
	}
}
