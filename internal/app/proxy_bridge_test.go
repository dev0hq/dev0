package app

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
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
	cfg.WebServer = "native"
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
	nextCfg.WebServer = "nginx"
	nextCfg.Proxy.Engine = "nginx"
	curCfg.Store(&nextCfg)
	mod.OnConfigChanged(cfg, nextCfg)

	if stopped := mod.api.GetNativeProxyStatus(); stopped.Running {
		t.Fatalf("expected native proxy to stop after config switch, got %+v", stopped)
	}
}
