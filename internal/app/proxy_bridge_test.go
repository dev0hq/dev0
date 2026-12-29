package app

import (
	"context"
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
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/vhosts"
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

func TestNativeProxyBridgeLifecycleReloadAndTap(t *testing.T) {
	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	siteA := filepath.Join(wwwRoot, "alpha")
	if err := os.MkdirAll(siteA, 0o755); err != nil {
		t.Fatalf("mkdir alpha: %v", err)
	}
	if err := os.WriteFile(filepath.Join(siteA, "index.html"), []byte("hello-alpha"), 0o644); err != nil {
		t.Fatalf("write alpha index: %v", err)
	}

	httpPort := reserveFreeLoopbackPort(t)
	httpsPort := reserveFreeLoopbackPort(t)

	cfg := config.Defaults(config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")})
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	cfg.BindAddress = "127.0.0.1"
	cfg.Proxy.Engine = "native"
	cfg.Proxy = config.ProxyConfig{
		Engine:         "native",
		HTTPPort:       httpPort,
		HTTPSPort:      httpsPort,
		TrafficCapture: true,
	}

	var curCfg atomic.Pointer[config.Config]
	curCfg.Store(&cfg)

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:  config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")},
		Config: func() config.Config { return *curCfg.Load() },
		Log:    func(_, _, _ string) {},
	}); err != nil {
		t.Fatalf("SitesModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	var tapped atomic.Pointer[proxy.TapEvent]
	mod.SetProxyTap(func(ev proxy.TapEvent) {
		cp := ev
		tapped.Store(&cp)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mod.Start(ctx)

	st := mod.api.GetNativeProxyStatus()
	if !st.Running || st.RouteCount != 1 {
		t.Fatalf("expected running native proxy with 1 route, got %+v", st)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+st.HTTPAddr+"/", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "alpha.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET alpha.test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "hello-alpha" {
		t.Fatalf("alpha.test resp: code=%d body=%q", resp.StatusCode, string(body))
	}

	ev := tapped.Load()
	if ev == nil || ev.RouteDomain != "alpha.test" || ev.StatusCode != http.StatusOK {
		t.Fatalf("expected tapped event for alpha.test, got %+v", ev)
	}
	ex := NativeProxyTapToExchange(*ev)
	if ex.Method != http.MethodGet || ex.StatusCode != http.StatusOK || ex.Host != "alpha.test" {
		t.Fatalf("unexpected converted exchange: %+v", ex)
	}

	// Add a second site and verify zero-downtime SyncVhostsNow reload.
	siteB := filepath.Join(wwwRoot, "beta")
	if err := os.MkdirAll(siteB, 0o755); err != nil {
		t.Fatalf("mkdir beta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(siteB, "index.html"), []byte("hello-beta"), 0o644); err != nil {
		t.Fatalf("write beta index: %v", err)
	}
	vhosts.InvalidateSitesCache()

	syncRes, err := mod.api.SyncVhostsNow(true)
	if err != nil {
		t.Fatalf("SyncVhostsNow(native): %v", err)
	}
	if syncRes.WebServer != "native" || !syncRes.Validated || !syncRes.Reloaded || syncRes.SitesCount != 2 {
		t.Fatalf("unexpected SyncVhostsNow result: %+v", syncRes)
	}

	reqB, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+st.HTTPAddr+"/", nil)
	reqB.Host = "beta.test"
	respB, err := http.DefaultClient.Do(reqB)
	if err != nil {
		t.Fatalf("GET beta.test: %v", err)
	}
	bodyB, _ := io.ReadAll(respB.Body)
	_ = respB.Body.Close()
	if respB.StatusCode != http.StatusOK || string(bodyB) != "hello-beta" {
		t.Fatalf("beta.test resp: code=%d body=%q", respB.StatusCode, string(bodyB))
	}

	// Switching engine away from native stops the server cleanly.
	nextCfg := cfg.Clone()
	nextCfg.Proxy.Engine = "nginx"
	nextCfg.Proxy.Engine = "nginx"
	curCfg.Store(&nextCfg)
	mod.OnConfigChanged(cfg, nextCfg)

	if stopped := mod.api.GetNativeProxyStatus(); stopped.Running {
		t.Fatalf("expected native proxy to stop after config switch, got %+v", stopped)
	}
}

func TestNativeProxyBridgeFastCGIKeepAliveAndHTTPOnlyFallback(t *testing.T) {
	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	siteA := filepath.Join(wwwRoot, "alpha")
	if err := os.MkdirAll(siteA, 0o755); err != nil {
		t.Fatalf("mkdir alpha: %v", err)
	}
	if err := os.WriteFile(filepath.Join(siteA, "index.html"), []byte("fallback-alpha"), 0o644); err != nil {
		t.Fatalf("write alpha index: %v", err)
	}

	httpPort := reserveFreeLoopbackPort(t)
	busyHTTPS, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy https port: %v", err)
	}
	defer func() { _ = busyHTTPS.Close() }()
	httpsPort := busyHTTPS.Addr().(*net.TCPAddr).Port

	cfg := config.Defaults(config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")})
	if !cfg.Proxy.FastCGIKeepAlive {
		t.Fatal("expected default Proxy.FastCGIKeepAlive=true")
	}
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	cfg.BindAddress = "127.0.0.1"
	cfg.Proxy.Engine = "native"
	cfg.Proxy.Engine = "native"
	cfg.Proxy.HTTPPort = httpPort
	cfg.Proxy.HTTPSPort = httpsPort

	var curCfg atomic.Pointer[config.Config]
	curCfg.Store(&cfg)

	var logMu sync.Mutex
	var logMsgs []string
	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:  config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")},
		Config: func() config.Config { return *curCfg.Load() },
		Log: func(_, level, msg string) {
			logMu.Lock()
			logMsgs = append(logMsgs, level+":"+msg)
			logMu.Unlock()
		},
	}); err != nil {
		t.Fatalf("SitesModule.Init: %v", err)
	}
	defer func() { _ = mod.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mod.Start(ctx)

	st := mod.api.GetNativeProxyStatus()
	if !st.Running || !st.HTTPOnlyFallback || st.HTTPSAddr != "" || !st.FastCGIKeepAlive {
		t.Fatalf("expected HTTP-only fallback running with FastCGIKeepAlive=true, got %+v", st)
	}

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+st.HTTPAddr+"/", nil)
	req.Host = "alpha.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET alpha.test over HTTP-only fallback: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "fallback-alpha" {
		t.Fatalf("unexpected fallback resp: code=%d body=%q", resp.StatusCode, string(body))
	}

	logMu.Lock()
	joined := strings.Join(logMsgs, "\n")
	logMu.Unlock()
	if !strings.Contains(strings.ToLower(joined), "http-only") {
		t.Fatalf("expected HTTP-only fallback warning log, got %q", joined)
	}

	// Disabling FastCGIKeepAlive triggers restart with FastCGIKeepAlive=false.
	nextCfg := cfg.Clone()
	nextCfg.Proxy.FastCGIKeepAlive = false
	curCfg.Store(&nextCfg)
	mod.OnConfigChanged(cfg, nextCfg)
	st2 := mod.api.GetNativeProxyStatus()
	if !st2.Running || st2.FastCGIKeepAlive || !st2.HTTPOnlyFallback {
		t.Fatalf("expected restarted HTTP-only proxy with FastCGIKeepAlive=false, got %+v", st2)
	}
}

func TestNativeProxyBridgeSkipsWhenDaemonOwnsProxyAndStaticPHPPortZero(t *testing.T) {
	baseDir := t.TempDir()
	wwwRoot := filepath.Join(baseDir, "www")
	staticDir := filepath.Join(wwwRoot, "static-site")
	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staticDir, "index.html"), []byte("static"), 0o644); err != nil {
		t.Fatal(err)
	}
	vhosts.InvalidateSitesCache()

	cfg := config.Defaults(config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")})
	cfg.WWWRoots = []string{wwwRoot}
	cfg.TLD = "test"
	cfg.BindAddress = "127.0.0.1"
	cfg.Proxy.Engine = "native"
	cfg.Proxy.Engine = "native"
	cfg.Proxy.HTTPPort = reserveFreeLoopbackPort(t)
	cfg.Proxy.HTTPSPort = reserveFreeLoopbackPort(t)
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnProxy = true

	var curCfg atomic.Pointer[config.Config]
	curCfg.Store(&cfg)

	deps := Deps{
		Paths:  config.Paths{BaseDir: baseDir, CertsDir: filepath.Join(baseDir, "certs")},
		Config: func() config.Config { return *curCfg.Load() },
		Log:    func(_, _, _ string) {},
	}
	mod := NewSitesModule()
	if err := mod.Init(deps); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mod.Close() }()

	// Static site route must have PHPPort=0.
	routes := mod.buildProxyRoutes(deps, cfg, "127.0.0.1")
	if len(routes) != 1 || routes[0].Runtime != "static" || routes[0].PHPPort != 0 {
		t.Fatalf("expected static route with PHPPort=0, got %+v", routes)
	}

	// Start must skip launching in-process proxy when daemon owns proxy.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	mod.Start(ctx)
	if st := mod.api.GetNativeProxyStatus(); st.Running {
		t.Fatalf("expected in-process proxy skipped when daemon.ownProxy=true, got %+v", st)
	}

	// Turning OwnProxy off starts in-process proxy; turning it back on stops it.
	offCfg := cfg.Clone()
	offCfg.Daemon.OwnProxy = false
	curCfg.Store(&offCfg)
	mod.OnConfigChanged(cfg, offCfg)
	if st := mod.api.GetNativeProxyStatus(); !st.Running {
		t.Fatalf("expected in-process proxy running when daemon.ownProxy=false, got %+v", st)
	}
	curCfg.Store(&cfg)
	mod.OnConfigChanged(offCfg, cfg)
	if st := mod.api.GetNativeProxyStatus(); st.Running {
		t.Fatalf("expected in-process proxy stopped when daemon.ownProxy=true again, got %+v", st)
	}
}

func TestGetNativeProxyStatusQueriesDaemonWhenOwned(t *testing.T) {
	origFn := queryDaemonProxyStatusFn
	t.Cleanup(func() { queryDaemonProxyStatusFn = origFn })

	cfg := config.Defaults(config.Paths{BaseDir: t.TempDir()})
	cfg.BindAddress = "127.0.0.1"
	cfg.Proxy.Engine = "native"
	cfg.Proxy.FastCGIKeepAlive = true
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnProxy = true

	mod := NewSitesModule()
	if err := mod.Init(Deps{
		Paths:  config.Paths{BaseDir: t.TempDir()},
		Config: func() config.Config { return cfg },
		Log:    func(_, _, _ string) {},
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mod.Close() }()

	queryDaemonProxyStatusFn = func(context.Context, string) (daemon.ProxyOwnerStatus, error) {
		return daemon.ProxyOwnerStatus{
			Owned:            true,
			Running:          true,
			HTTPPort:         8080,
			HTTPSPort:        8443,
			Routes:           5,
			FastCGIKeepAlive: true,
			HTTPOnlyFallback: true,
		}, nil
	}
	st := mod.api.GetNativeProxyStatus()
	if !st.Running || st.HTTPAddr != "127.0.0.1:8080" || st.HTTPSAddr != "127.0.0.1:8443" || st.RouteCount != 5 || !st.FastCGIKeepAlive || !st.HTTPOnlyFallback {
		t.Fatalf("expected daemon proxy status reflected, got %+v", st)
	}

	queryDaemonProxyStatusFn = func(context.Context, string) (daemon.ProxyOwnerStatus, error) {
		return daemon.ProxyOwnerStatus{}, io.EOF
	}
	errSt := mod.api.GetNativeProxyStatus()
	if errSt.Running || errSt.LastError == "" {
		t.Fatalf("expected offline daemon error surfaced, got %+v", errSt)
	}
}
