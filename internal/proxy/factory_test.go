package proxy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

func reservePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestServerFactoryFastCGIKeepAlive(t *testing.T) {
	paths, err := config.ResolvePaths(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults(paths)
	if !cfg.Proxy.FastCGIKeepAlive {
		t.Fatal("expected default Proxy.FastCGIKeepAlive=true")
	}

	srv, err := NewServerFromConfig(cfg, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewServerFromConfig: %v", err)
	}
	if !srv.FastCGIKeepAlive() || !srv.fcgi.KeepAlive {
		t.Fatalf("expected FastCGIKeepAlive enabled on server and FCGIClient")
	}

	cfg.Proxy.FastCGIKeepAlive = false
	srvOff, err := NewServerFromConfig(cfg, nil, nil, nil)
	if err != nil {
		t.Fatalf("NewServerFromConfig(false): %v", err)
	}
	if srvOff.FastCGIKeepAlive() || srvOff.fcgi.KeepAlive {
		t.Fatal("expected FastCGIKeepAlive disabled when config is false")
	}
}

func TestStartWithHTTPFallbackOnHTTPSBindFailure(t *testing.T) {
	docRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(docRoot, "index.html"), []byte("http-only-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hold HTTPS port busy so HTTPS bind deterministically fails.
	busyHTTPS, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy https port: %v", err)
	}
	defer func() { _ = busyHTTPS.Close() }()
	httpsPort := busyHTTPS.Addr().(*net.TCPAddr).Port
	httpPort := reservePort(t)

	var logMu sync.Mutex
	var logs []string
	paths, _ := config.ResolvePaths(t.TempDir())
	cfg := config.Defaults(paths)
	cfg.Proxy.HTTPPort = httpPort
	cfg.Proxy.HTTPSPort = httpsPort

	routes := []Route{{Domain: "fallback.test", DocRoot: docRoot}}

	// Strict Start must still fail when HTTPS bind fails.
	strictSrv, err := NewServerFromConfig(cfg, routes, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := strictSrv.Start(ctx); !errors.Is(err, ErrHTTPSBindFailed) {
		t.Fatalf("expected strict Start to return ErrHTTPSBindFailed, got %v", err)
	}
	if strictSrv.Running() {
		t.Fatal("expected strictSrv not running after failed Start")
	}

	// StartWithHTTPFallback must keep HTTP serving and emit a clear warning.
	srv, err := NewServerFromConfig(cfg, routes, nil, func(format string, args ...any) {
		logMu.Lock()
		logs = append(logs, format)
		logMu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	httpOnly, fallbackErr, startErr := srv.StartWithHTTPFallback(ctx)
	if startErr != nil {
		t.Fatalf("StartWithHTTPFallback failed: %v", startErr)
	}
	t.Cleanup(func() { _ = srv.Stop(context.Background()) })

	if !httpOnly || !errors.Is(fallbackErr, ErrHTTPSBindFailed) {
		t.Fatalf("expected httpOnly=true with ErrHTTPSBindFailed, got httpOnly=%v fallbackErr=%v", httpOnly, fallbackErr)
	}
	if srv.HTTPAddr() == "" || srv.HTTPSAddr() != "" {
		t.Fatalf("expected HTTP bound and HTTPS empty, got http=%q https=%q", srv.HTTPAddr(), srv.HTTPSAddr())
	}

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.HTTPAddr()+"/", nil)
	req.Host = "fallback.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET fallback.test over HTTP-only: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "http-only-ok" {
		t.Fatalf("unexpected fallback response: code=%d body=%q", resp.StatusCode, string(body))
	}

	logMu.Lock()
	joined := strings.Join(logs, " ")
	logMu.Unlock()
	if !strings.Contains(strings.ToLower(joined), "http-only") {
		t.Fatalf("expected HTTP-only warning log, got %q", joined)
	}

	// If HTTP port itself is busy, fallback must return an error.
	busyHTTP, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busyHTTP.Close() }()
	badCfg := cfg
	badCfg.Proxy.HTTPPort = busyHTTP.Addr().(*net.TCPAddr).Port
	badSrv, err := NewServerFromConfig(badCfg, routes, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := badSrv.StartWithHTTPFallback(ctx); err == nil {
		_ = badSrv.Stop(context.Background())
		t.Fatal("expected StartWithHTTPFallback to fail when HTTP bind fails")
	}
}

func TestServerConfigFromConfigWithPathsAndHTTPOnlyNoRedirect(t *testing.T) {
	dir := t.TempDir()
	certsDir := filepath.Join(dir, "certs")
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(certsDir, "dev0-root-ca.crt")
	if err := os.WriteFile(caPath, []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}
	paths := config.Paths{BaseDir: dir, CertsDir: certsDir}
	cfg := config.Defaults(paths)
	sc := ServerConfigFromConfigWithPaths(cfg, paths, nil, nil, nil)
	if sc.UpstreamCAFile != caPath {
		t.Fatalf("UpstreamCAFile = %q, want %q", sc.UpstreamCAFile, caPath)
	}
	if !sc.ForceAttemptHTTP2 || !sc.RedirectHTTPS || sc.FastCGIMaxIdle != DefaultFastCGIMaxIdleConns {
		t.Fatalf("unexpected ServerConfig defaults: H2=%v RedirectHTTPS=%v MaxIdle=%d", sc.ForceAttemptHTTP2, sc.RedirectHTTPS, sc.FastCGIMaxIdle)
	}

	// Verify HTTP-only fallback does NOT redirect TLS-enabled routes to a dead HTTPS port.
	docRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(docRoot, "index.html"), []byte("no-redirect-ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	busyHTTPS, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busyHTTPS.Close() }()
	cfg.Proxy.HTTPPort = reservePort(t)
	cfg.Proxy.HTTPSPort = busyHTTPS.Addr().(*net.TCPAddr).Port
	certFile, keyFile := writeSelfSignedCert(t, dir, "tls.test", "12345")
	srv, err := NewServerFromConfig(cfg, []Route{{Domain: "tls.test", DocRoot: docRoot, TLSEnabled: true, RedirectHTTPS: true, CertFile: certFile, KeyFile: keyFile}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	httpOnly, _, err := srv.StartWithHTTPFallback(ctx)
	if err != nil || !httpOnly {
		t.Fatalf("StartWithHTTPFallback: httpOnly=%v err=%v", httpOnly, err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	noRedirClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.HTTPAddr()+"/", nil)
	req.Host = "tls.test"
	resp, err := noRedirClient.Do(req)
	if err != nil {
		t.Fatalf("GET tls.test: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "no-redirect-ok" {
		t.Fatalf("expected 200 without dead HTTPS redirect, got code=%d body=%q loc=%q", resp.StatusCode, string(body), resp.Header.Get("Location"))
	}
}
