package proxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/fsutil"
)

func TestNormalizeHostAndRouteTableHotSwapRace(t *testing.T) {
	okCases := map[string]string{
		"APP.TEST":          "app.test",
		"app.test:8080":     "app.test",
		"app.test.":         "app.test",
		"127.0.0.1:8000":    "127.0.0.1",
		"[::1]:443":         "::1",
		"[::1]":             "::1",
		"sub-1.my-app.test": "sub-1.my-app.test",
	}
	for in, want := range okCases {
		got, err := NormalizeHost(in)
		if err != nil {
			t.Errorf("NormalizeHost(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeHost(%q) = %q, want %q", in, got, want)
		}
	}

	badCases := []string{
		"",
		"app.test\r\nX-Injected: 1",
		"app.test/foo",
		"app.test\\foo",
		"app..test",
		"user@app.test",
		"-bad.test",
		"bad-.test",
		"app.test:0",
		"app.test:99999",
		"app.test:abc",
		"app.test:",
		"app.test?q=1",
		"app.test#frag",
		"app test",
	}
	for _, in := range badCases {
		if got, err := NormalizeHost(in); err == nil {
			t.Errorf("NormalizeHost(%q) = %q, want error", in, got)
		}
	}

	for _, blocked := range []string{"/.env", "/.env.local", "/.git/config", "/sub/.htaccess", "/.htpasswd"} {
		if !isBlockedDotPath(blocked) {
			t.Errorf("expected isBlockedDotPath(%q) = true", blocked)
		}
	}
	for _, allowed := range []string{"/index.php", "/assets/app.js", "/.well-known/acme-challenge/tok"} {
		if isBlockedDotPath(allowed) {
			t.Errorf("expected isBlockedDotPath(%q) = false", allowed)
		}
	}

	rt, err := NewRouteTable(Route{Domain: "a.test", ProxyPort: 3000})
	if err != nil {
		t.Fatalf("NewRouteTable: %v", err)
	}

	// Concurrent hot-swap + lock-free lookup under -race.
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					if r, ok := rt.Lookup("a.test:80"); ok {
						if r.ProxyPort != 3000 && r.ProxyPort != 4000 {
							t.Errorf("unexpected ProxyPort %d", r.ProxyPort)
						}
					}
				}
			}
		}()
	}

	for i := 0; i < 200; i++ {
		port := 3000
		if i%2 == 1 {
			port = 4000
		}
		if err := rt.Replace([]Route{
			{Domain: "A.TEST", ProxyPort: port},
			{Domain: fmt.Sprintf("dyn-%d.test", i), ProxyPort: 5000 + i},
		}); err != nil {
			t.Fatalf("Replace(%d): %v", i, err)
		}
	}
	close(stop)
	wg.Wait()

	// Invalid reload must preserve previous snapshot.
	prevLen := rt.Len()
	if err := rt.Replace([]Route{{Domain: "bad/host"}}); err == nil {
		t.Fatal("expected error for invalid reload")
	}
	if rt.Len() != prevLen {
		t.Fatalf("route table mutated on failed Replace: got %d, want %d", rt.Len(), prevLen)
	}
}

func TestLoopbackOnlyEnforcement(t *testing.T) {
	badAddrs := []string{
		"0.0.0.0:8080",
		":8080",
		"[::]:8080",
		"192.168.1.10:8080",
		"10.0.0.1:8080",
		"localhost:8080",
		"example.com:80",
		"127.0.0.1:99999",
		"127.0.0.1:-1",
	}
	for _, addr := range badAddrs {
		if _, err := NewServer(ServerConfig{HTTPAddr: addr}); err == nil {
			t.Errorf("NewServer accepted non-loopback/invalid HTTPAddr %q", addr)
		}
		if _, err := NewServer(ServerConfig{HTTPSAddr: addr}); err == nil {
			t.Errorf("NewServer accepted non-loopback/invalid HTTPSAddr %q", addr)
		}
	}

	srv, err := NewServer(ServerConfig{HTTPAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("NewServer loopback failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(ctx) }()

	if !strings.HasPrefix(srv.HTTPAddr(), "127.0.0.1:") {
		t.Fatalf("expected 127.0.0.1 bind, got %q", srv.HTTPAddr())
	}
}

func TestStaticPathConfinement(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()

	writeTestFile(t, filepath.Join(dir, "index.html"), []byte("<h1>hello</h1>"))
	writeTestFile(t, filepath.Join(dir, "assets", "app.css"), []byte("body{}"))
	writeTestFile(t, filepath.Join(outside, "secret.txt"), []byte("top-secret"))

	got, err := ResolveStaticPath(dir, "/assets/app.css")
	if err != nil {
		t.Fatalf("ResolveStaticPath valid: %v", err)
	}
	if filepath.Base(got) != "app.css" {
		t.Fatalf("unexpected resolved file: %q", got)
	}

	traversals := []string{
		"/../secret.txt",
		"/assets/../../secret.txt",
		"/..\\secret.txt",
		"/assets/app.css\x00.png",
		"/../../etc/passwd",
		"/index.php::$DATA",
		"/index.php:stream",
		"/index.php.",
		"/index.php ",
		"/index.php. ",
		"/dir./index.php",
		"/dir /app.css",
		"/C:/Windows/win.ini",
	}
	for _, p := range traversals {
		if _, err := ResolveStaticPath(dir, p); !errors.Is(err, ErrPathTraversal) {
			t.Errorf("ResolveStaticPath(%q) err = %v, want ErrPathTraversal", p, err)
		}
	}

	// Verify servePHP rejects Windows NTFS ADS and trailing dot/space source disclosure probes with 403.
	writeTestFile(t, filepath.Join(dir, "secret.php"), []byte("<?php echo 'TOP_SECRET';"))
	phpSrv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "php-sec.test", DocRoot: dir, Runtime: "php", PHPPort: 19999}},
	})
	if err != nil {
		t.Fatalf("NewServer php-sec: %v", err)
	}
	for _, p := range []string{"/secret.php::$DATA", "/secret.php:stream", "/secret.php.", "/secret.php ", "/secret.php. "} {
		preq := httptest.NewRequest(http.MethodGet, "http://php-sec.test/", nil)
		preq.URL.Path = p
		prec := httptest.NewRecorder()
		phpSrv.ServeHTTP(prec, preq)
		if prec.Code != http.StatusForbidden {
			t.Errorf("servePHP(%q) status = %d, want 403 (body=%q)", p, prec.Code, prec.Body.String())
		}
		if strings.Contains(prec.Body.String(), "TOP_SECRET") {
			t.Fatalf("servePHP(%q) disclosed PHP source!", p)
		}
	}
	// Symlink inside docRoot pointing to secret.php must never be served statically by servePHP.
	if err := os.Symlink(filepath.Join(dir, "secret.php"), filepath.Join(dir, "alias.txt")); err == nil {
		preq := httptest.NewRequest(http.MethodGet, "http://php-sec.test/alias.txt", nil)
		prec := httptest.NewRecorder()
		phpSrv.ServeHTTP(prec, preq)
		if prec.Code != http.StatusForbidden || strings.Contains(prec.Body.String(), "TOP_SECRET") {
			t.Fatalf("servePHP symlink to .php: code=%d body=%q", prec.Code, prec.Body.String())
		}
	}

	// Best-effort symlink escape test (may require Developer Mode on Windows).
	linkPath := filepath.Join(dir, "escape.txt")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), linkPath); err == nil {
		if _, err := ResolveStaticPath(dir, "/escape.txt"); !errors.Is(err, ErrPathTraversal) {
			t.Errorf("symlink escape not blocked: got err=%v", err)
		}
	}

	srv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "static.test", DocRoot: dir, Runtime: "static"}},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://static.test/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("static index: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// Direct traversal via Handler returns 403.
	travReq := httptest.NewRequest(http.MethodGet, "http://static.test/assets/../../secret.txt", nil)
	travReq.URL.Path = "/assets/../../secret.txt"
	travRec := httptest.NewRecorder()
	srv.ServeHTTP(travRec, travReq)
	if travRec.Code != http.StatusForbidden {
		t.Fatalf("traversal status = %d, want 403", travRec.Code)
	}
}

func TestReverseProxyWebSocketSSEAndTap(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "no hijack", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nX-Upstream-Host: " + r.Host + "\r\n\r\n")
			_ = rw.Flush()
			line, _ := rw.ReadString('\n')
			_, _ = rw.WriteString("echo:" + line)
			_ = rw.Flush()
			return
		}
		if r.URL.Path == "/events" {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("data: ping\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Seen-Host", r.Host)
		w.Header().Set("X-Forwarded-Proto-Seen", r.Header.Get("X-Forwarded-Proto"))
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, "method=%s body=%s", r.Method, string(b))
	}))
	defer upstream.Close()

	_, portStr, _ := net.SplitHostPort(strings.TrimPrefix(upstream.URL, "http://"))
	var port int
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	var tapped atomic.Pointer[TapEvent]
	srv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "api.test", ProxyPort: port, Runtime: "proxy"}},
		Tap: func(ev TapEvent) {
			cp := ev
			tapped.Store(&cp)
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(ctx) }()

	// 1. Standard POST reverse proxy + tap capture.
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+srv.HTTPAddr()+"/submit", strings.NewReader("hello=dev0"))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Host = "api.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("Do POST: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST status = %d, want 201", resp.StatusCode)
	}
	if string(body) != "method=POST body=hello=dev0" {
		t.Fatalf("POST body = %q", string(body))
	}
	if resp.Header.Get("X-Seen-Host") != "api.test" {
		t.Fatalf("X-Seen-Host = %q, want api.test", resp.Header.Get("X-Seen-Host"))
	}
	if resp.Header.Get("X-Forwarded-Proto-Seen") != "http" {
		t.Fatalf("X-Forwarded-Proto = %q, want http", resp.Header.Get("X-Forwarded-Proto-Seen"))
	}
	var ev *TapEvent
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if ev = tapped.Load(); ev != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ev == nil || ev.StatusCode != http.StatusCreated || string(ev.ReqBody) != "hello=dev0" || ev.RouteDomain != "api.test" {
		t.Fatalf("unexpected TapEvent: %+v", ev)
	}

	// 2. SSE streaming passthrough.
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+srv.HTTPAddr()+"/events", nil)
	sseReq.Host = "api.test"
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("Do SSE: %v", err)
	}
	sseBody, _ := io.ReadAll(sseResp.Body)
	_ = sseResp.Body.Close()
	if string(sseBody) != "data: ping\n\n" {
		t.Fatalf("SSE body = %q", string(sseBody))
	}

	// 3. WebSocket upgrade passthrough even with TapFunc active (Hijacker support).
	rawConn, err := net.DialTimeout("tcp", srv.HTTPAddr(), 2*time.Second)
	if err != nil {
		t.Fatalf("Dial WS: %v", err)
	}
	defer func() { _ = rawConn.Close() }()
	_ = rawConn.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = rawConn.Write([]byte("GET /ws HTTP/1.1\r\nHost: api.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n"))
	br := bufio.NewReader(rawConn)
	statusLine, err := br.ReadString('\n')
	if err != nil || !strings.Contains(statusLine, "101") {
		t.Fatalf("WS upgrade status = %q err=%v", statusLine, err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("WS headers read: %v", err)
		}
		if line == "\r\n" {
			break
		}
	}
	_, _ = rawConn.Write([]byte("ping-ws\n"))
	echoLine, err := br.ReadString('\n')
	if err != nil || echoLine != "echo:ping-ws\n" {
		t.Fatalf("WS echo = %q err=%v", echoLine, err)
	}
}

func TestFastCGIRoundTripAndScriptConfinement(t *testing.T) {
	docRoot := t.TempDir()
	writeTestFile(t, filepath.Join(docRoot, "index.php"), []byte("<?php echo 'ok';"))
	writeTestFile(t, filepath.Join(docRoot, "style.css"), []byte("a{}"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock fcgi: %v", err)
	}
	defer func() { _ = ln.Close() }()

	receivedParams := make(chan map[string]string, 1)
	receivedStdin := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var paramsBuf, stdinBuf bytes.Buffer
		var reqID uint16
		for {
			rec, err := DecodeFCGIRecord(conn)
			if err != nil {
				return
			}
			reqID = rec.RequestID
			switch rec.Type {
			case fcgiParams:
				paramsBuf.Write(rec.Content)
			case fcgiStdin:
				if len(rec.Content) == 0 {
					receivedParams <- decodeFCGIParamsTest(paramsBuf.Bytes())
					receivedStdin <- stdinBuf.String()
					_ = EncodeFCGIRecord(conn, FCGIRecord{
						Type:      fcgiStdout,
						RequestID: reqID,
						Content:   []byte("Status: 201 Created\r\nContent-Type: text/plain\r\nX-PHP: yes\r\n\r\nHello from mock PHP!"),
					})
					_ = EncodeFCGIRecord(conn, FCGIRecord{
						Type:      fcgiStderr,
						RequestID: reqID,
						Content:   []byte("notice: test"),
					})
					end := make([]byte, 8)
					end[4] = fcgiRequestComplete
					_ = EncodeFCGIRecord(conn, FCGIRecord{
						Type:      fcgiEndRequest,
						RequestID: reqID,
						Content:   end,
					})
					return
				}
				stdinBuf.Write(rec.Content)
			}
		}
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var fcgiPort int
	_, _ = fmt.Sscanf(portStr, "%d", &fcgiPort)

	var loggedStderr atomic.Value
	srv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "php.test", DocRoot: docRoot, Runtime: "php", PHPPort: fcgiPort}},
		ErrorLog: func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			if strings.Contains(msg, "stderr") {
				loggedStderr.Store(msg)
			}
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://php.test/index.php/users/42?a=1", strings.NewReader("name=dev0"))
	req.Header.Set("Proxy", "evil.example:9999")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("FCGI status = %d, want 201 (body=%q)", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "Hello from mock PHP!" {
		t.Fatalf("FCGI body = %q", rec.Body.String())
	}
	if rec.Header().Get("X-PHP") != "yes" {
		t.Fatalf("missing X-PHP header")
	}

	params := <-receivedParams
	if params["PATH_INFO"] != "/users/42" {
		t.Errorf("PATH_INFO = %q, want /users/42", params["PATH_INFO"])
	}
	if params["QUERY_STRING"] != "a=1" {
		t.Errorf("QUERY_STRING = %q, want a=1", params["QUERY_STRING"])
	}
	if _, leaked := params["HTTP_PROXY"]; leaked {
		t.Errorf("HTTP_PROXY must be stripped (httpoxy protection)")
	}
	if got := <-receivedStdin; got != "name=dev0" {
		t.Errorf("STDIN = %q, want name=dev0", got)
	}
	if s, _ := loggedStderr.Load().(string); !strings.Contains(s, "notice: test") {
		t.Errorf("expected stderr log containing notice: test, got %q", s)
	}

	// Non-PHP asset served directly as static file.
	cssReq := httptest.NewRequest(http.MethodGet, "http://php.test/style.css", nil)
	cssRec := httptest.NewRecorder()
	srv.ServeHTTP(cssRec, cssReq)
	if cssRec.Code != http.StatusOK || cssRec.Body.String() != "a{}" {
		t.Fatalf("static css on php route: code=%d body=%q", cssRec.Code, cssRec.Body.String())
	}

	// Traversal on PHP route must be blocked.
	badReq := httptest.NewRequest(http.MethodGet, "http://php.test/../../evil.php", nil)
	badReq.URL.Path = "/../../evil.php"
	badRec := httptest.NewRecorder()
	srv.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("php traversal status = %d, want 403", badRec.Code)
	}
}

func TestLaravelFrontControllerFallback(t *testing.T) {
	projectDir := t.TempDir()
	publicDir := filepath.Join(projectDir, "public")
	writeTestFile(t, filepath.Join(publicDir, "index.php"), []byte("<?php echo 'laravel';"))
	writeTestFile(t, filepath.Join(publicDir, "build", "app.js"), []byte("console.log('ok')"))

	// Pretty URL /users/42 resolves to public/index.php with SCRIPT_NAME=/index.php.
	scriptFile, scriptName, pathInfo, err := ResolveScriptFilename(publicDir, "/users/42")
	if err != nil {
		t.Fatalf("ResolveScriptFilename(/users/42) err = %v", err)
	}
	if filepath.Base(scriptFile) != "index.php" || scriptName != "/index.php" || pathInfo != "" {
		t.Fatalf("got (%q, %q, %q), want (*index.php, /index.php, \"\")", scriptFile, scriptName, pathInfo)
	}

	// Explicit nonexistent .php file must return os.ErrNotExist (404), not silently fall back.
	if _, _, _, err := ResolveScriptFilename(publicDir, "/missing.php"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ResolveScriptFilename(/missing.php) err = %v, want os.ErrNotExist", err)
	}

	// Traversal must still fail closed with ErrPathTraversal.
	if _, _, _, err := ResolveScriptFilename(publicDir, "/../.env"); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("ResolveScriptFilename(/../.env) err = %v, want ErrPathTraversal", err)
	}

	// End-to-end mock FastCGI check verifying REQUEST_URI=/users/42?page=2 & SCRIPT_NAME=/index.php.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock fcgi: %v", err)
	}
	defer func() { _ = ln.Close() }()

	gotParams := make(chan map[string]string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var paramsBuf bytes.Buffer
		var reqID uint16
		for {
			rec, err := DecodeFCGIRecord(conn)
			if err != nil {
				return
			}
			reqID = rec.RequestID
			switch rec.Type {
			case fcgiParams:
				paramsBuf.Write(rec.Content)
			case fcgiStdin:
				if len(rec.Content) == 0 {
					gotParams <- decodeFCGIParamsTest(paramsBuf.Bytes())
					_ = EncodeFCGIRecord(conn, FCGIRecord{
						Type:      fcgiStdout,
						RequestID: reqID,
						Content:   []byte("Content-Type: application/json\r\n\r\n{\"user\":42}"),
					})
					end := make([]byte, 8)
					end[4] = fcgiRequestComplete
					_ = EncodeFCGIRecord(conn, FCGIRecord{Type: fcgiEndRequest, RequestID: reqID, Content: end})
					return
				}
			}
		}
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	var fcgiPort int
	_, _ = fmt.Sscanf(portStr, "%d", &fcgiPort)

	srv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "laravel.test", DocRoot: publicDir, Runtime: "php", PHPPort: fcgiPort}},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://laravel.test/users/42?page=2", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"user":42}` {
		t.Fatalf("Laravel pretty URL resp: code=%d body=%q", rec.Code, rec.Body.String())
	}

	params := <-gotParams
	if params["SCRIPT_NAME"] != "/index.php" {
		t.Errorf("SCRIPT_NAME = %q, want /index.php", params["SCRIPT_NAME"])
	}
	if params["REQUEST_URI"] != "/users/42?page=2" {
		t.Errorf("REQUEST_URI = %q, want /users/42?page=2", params["REQUEST_URI"])
	}
	if params["REDIRECT_STATUS"] != "200" {
		t.Errorf("REDIRECT_STATUS = %q, want 200", params["REDIRECT_STATUS"])
	}

	// Static asset inside public/ still served directly without hitting FastCGI.
	jsReq := httptest.NewRequest(http.MethodGet, "http://laravel.test/build/app.js", nil)
	jsRec := httptest.NewRecorder()
	srv.ServeHTTP(jsRec, jsReq)
	if jsRec.Code != http.StatusOK || jsRec.Body.String() != "console.log('ok')" {
		t.Fatalf("Laravel static asset resp: code=%d body=%q", jsRec.Code, jsRec.Body.String())
	}
}

func TestAliasesBindAddressRedirectAndPathRoutes(t *testing.T) {
	apiBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "api:%s", r.URL.Path)
	}))
	defer apiBackend.Close()
	_, apiPortStr, _ := net.SplitHostPort(strings.TrimPrefix(apiBackend.URL, "http://"))
	var apiPort int
	_, _ = fmt.Sscanf(apiPortStr, "%d", &apiPort)

	adminBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprintf(w, "admin:%s", r.URL.Path)
	}))
	defer adminBackend.Close()

	docRoot := t.TempDir()
	writeTestFile(t, filepath.Join(docRoot, "index.html"), []byte("home"))
	certFile, keyFile := writeSelfSignedCert(t, docRoot, "app.test", "11")

	// Reject duplicate aliases across routes.
	if _, err := NewRouteTable(
		Route{Domain: "a.test", Aliases: []string{"shared.test"}, DocRoot: docRoot},
		Route{Domain: "b.test", Aliases: []string{"shared.test"}, DocRoot: docRoot},
	); err == nil {
		t.Fatal("expected error for duplicate alias across routes")
	}

	// Reject non-loopback BindAddress and non-loopback PathRoute Target.
	if _, err := NewServer(ServerConfig{HTTPAddr: "127.0.0.1:0", BindAddress: "0.0.0.0"}); err == nil {
		t.Fatal("expected error for non-loopback ServerConfig.BindAddress")
	}
	if _, err := NewRouteTable(Route{
		Domain:     "bad.test",
		PathRoutes: []PathRoute{{Prefix: "/api", Target: "http://example.com:8080"}},
	}); err == nil {
		t.Fatal("expected error for non-loopback PathRoute target")
	}

	srv, err := NewServer(ServerConfig{
		HTTPAddr:    "127.0.0.1:0",
		HTTPSAddr:   "127.0.0.1:8443",
		BindAddress: "127.0.0.1",
		Routes: []Route{
			{
				Domain:      "app.test",
				Aliases:     []string{"www.app.test", "APP.TEST"},
				DocRoot:     docRoot,
				Runtime:     "static",
				BindAddress: "127.0.0.1",
				PathRoutes: []PathRoute{
					{Prefix: "/api", ProxyPort: apiPort, StripPrefix: true},
					{Prefix: "/api/admin", Target: adminBackend.URL},
				},
			},
			{
				Domain:        "secure.test",
				DocRoot:       docRoot,
				Runtime:       "static",
				TLSEnabled:    true,
				RedirectHTTPS: true,
				CertFile:      certFile,
				KeyFile:       keyFile,
			},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	// Alias lookup serves static home.
	aliasReq := httptest.NewRequest(http.MethodGet, "http://www.app.test/", nil)
	aliasRec := httptest.NewRecorder()
	srv.ServeHTTP(aliasRec, aliasReq)
	if aliasRec.Code != http.StatusOK || aliasRec.Body.String() != "home" {
		t.Fatalf("alias resp: code=%d body=%q", aliasRec.Code, aliasRec.Body.String())
	}

	// Path-prefix route /api/v1/items strips /api prefix.
	apiReq := httptest.NewRequest(http.MethodGet, "http://app.test/api/v1/items", nil)
	apiRec := httptest.NewRecorder()
	srv.ServeHTTP(apiRec, apiReq)
	if apiRec.Code != http.StatusOK || apiRec.Body.String() != "api:/v1/items" {
		t.Fatalf("/api path route resp: code=%d body=%q", apiRec.Code, apiRec.Body.String())
	}

	// Longest-prefix match /api/admin/users routes to adminBackend without stripping prefix.
	adminReq := httptest.NewRequest(http.MethodGet, "http://app.test/api/admin/users", nil)
	adminRec := httptest.NewRecorder()
	srv.ServeHTTP(adminRec, adminReq)
	if adminRec.Code != http.StatusOK || adminRec.Body.String() != "admin:/api/admin/users" {
		t.Fatalf("/api/admin path route resp: code=%d body=%q", adminRec.Code, adminRec.Body.String())
	}

	// HTTP -> HTTPS redirect on GET (301) and POST (308).
	getRedirReq := httptest.NewRequest(http.MethodGet, "http://secure.test/dashboard?tab=1", nil)
	getRedirRec := httptest.NewRecorder()
	srv.ServeHTTP(getRedirRec, getRedirReq)
	if getRedirRec.Code != http.StatusMovedPermanently || getRedirRec.Header().Get("Location") != "https://secure.test:8443/dashboard?tab=1" {
		t.Fatalf("GET redirect: code=%d loc=%q", getRedirRec.Code, getRedirRec.Header().Get("Location"))
	}

	postRedirReq := httptest.NewRequest(http.MethodPost, "http://secure.test/submit", nil)
	postRedirRec := httptest.NewRecorder()
	srv.ServeHTTP(postRedirRec, postRedirReq)
	if postRedirRec.Code != http.StatusPermanentRedirect || postRedirRec.Header().Get("Location") != "https://secure.test:8443/submit" {
		t.Fatalf("POST redirect: code=%d loc=%q", postRedirRec.Code, postRedirRec.Header().Get("Location"))
	}
}

func TestSNICertLookupReloadAndLRU(t *testing.T) {
	dir := t.TempDir()
	certA, keyA := writeSelfSignedCert(t, dir, "a.test", "1")
	certB, keyB := writeSelfSignedCert(t, dir, "b.test", "2")
	certC, keyC := writeSelfSignedCert(t, dir, "c.test", "3")

	rt, err := NewRouteTable(
		Route{Domain: "a.test", TLSEnabled: true, CertFile: certA, KeyFile: keyA},
		Route{Domain: "b.test", TLSEnabled: true, CertFile: certB, KeyFile: keyB},
		Route{Domain: "c.test", TLSEnabled: true, CertFile: certC, KeyFile: keyC},
	)
	if err != nil {
		t.Fatalf("NewRouteTable: %v", err)
	}

	store := NewSNIStore(rt, 2)
	cfg := store.TLSConfig()
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Fatalf("MinVersion = %#x, want TLS 1.2", cfg.MinVersion)
	}
	if len(cfg.NextProtos) < 2 || cfg.NextProtos[0] != "h2" {
		t.Fatalf("NextProtos = %v, want [h2 http/1.1]", cfg.NextProtos)
	}

	cA, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "A.TEST"})
	if err != nil {
		t.Fatalf("GetCertificate a.test: %v", err)
	}
	if leaf, err := x509.ParseCertificate(cA.Certificate[0]); err != nil || leaf.Subject.CommonName != "a.test" {
		t.Fatalf("unexpected leaf cert for a.test: %v", err)
	}

	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "b.test"}); err != nil {
		t.Fatalf("GetCertificate b.test: %v", err)
	}
	if store.CachedCount() != 2 {
		t.Fatalf("CachedCount = %d, want 2", store.CachedCount())
	}

	// Third domain must evict LRU (a.test) keeping cache bounded to maxEntries=2.
	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "c.test"}); err != nil {
		t.Fatalf("GetCertificate c.test: %v", err)
	}
	if store.CachedCount() != 2 {
		t.Fatalf("CachedCount after eviction = %d, want 2", store.CachedCount())
	}

	// Unknown or missing SNI rejected cleanly.
	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: ""}); err == nil {
		t.Error("expected error for empty SNI")
	}
	if _, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "unknown.test"}); err == nil {
		t.Error("expected error for unknown SNI")
	}

	// Rotate cert for b.test with new modtime/content and confirm automatic reload.
	time.Sleep(20 * time.Millisecond)
	newCertB, newKeyB := writeSelfSignedCert(t, filepath.Join(dir, "rot"), "b.test", "99")
	certBytes, _ := os.ReadFile(newCertB)
	keyBytes, _ := os.ReadFile(newKeyB)
	writeTestFile(t, certB, certBytes)
	writeTestFile(t, keyB, keyBytes)

	reloadedB, err := cfg.GetCertificate(&tls.ClientHelloInfo{ServerName: "b.test"})
	if err != nil {
		t.Fatalf("GetCertificate rotated b.test: %v", err)
	}
	leafB, err := x509.ParseCertificate(reloadedB.Certificate[0])
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	if leafB.SerialNumber.String() != "99" {
		t.Fatalf("rotated cert serial = %s, want 99", leafB.SerialNumber.String())
	}

	// Full TLS handshake through Server over HTTPS loopback listener.
	srv, err := NewServer(ServerConfig{
		HTTPSAddr: "127.0.0.1:0",
		Routes: []Route{{
			Domain:     "a.test",
			DocRoot:    dir,
			Runtime:    "static",
			TLSEnabled: true,
			CertFile:   certA,
			KeyFile:    keyA,
		}},
	})
	if err != nil {
		t.Fatalf("NewServer HTTPS: %v", err)
	}
	writeTestFile(t, filepath.Join(dir, "index.html"), []byte("secure-ok"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start HTTPS: %v", err)
	}
	defer func() { _ = srv.Stop(ctx) }()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // self-signed test cert
				ServerName:         "a.test",
				NextProtos:         []string{"h2", "http/1.1"},
			},
			ForceAttemptHTTP2: true,
		},
	}
	defer client.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+srv.HTTPSAddr()+"/", nil)
	req.Host = "a.test"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTPS GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "secure-ok" {
		t.Fatalf("HTTPS resp: code=%d body=%q", resp.StatusCode, string(body))
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dir, err)
	}
	if err := fsutil.WriteAtomicTemp(dir, ".tmp-*", path, data, 0o600); err != nil {
		t.Fatalf("WriteAtomicTemp(%s): %v", path, err)
	}
}

func writeSelfSignedCert(t *testing.T, dir, cn, serialStr string) (certPath, keyPath string) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	serial, _ := new(big.Int).SetString(serialStr, 10)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: cn},
		DNSNames:     []string{cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	certPath = filepath.Join(dir, cn+".crt")
	keyPath = filepath.Join(dir, cn+".key")
	writeTestFile(t, certPath, certPEM)
	writeTestFile(t, keyPath, keyPEM)
	return certPath, keyPath
}

func decodeFCGIParamsTest(data []byte) map[string]string {
	out := make(map[string]string)
	i := 0
	readLen := func() (int, bool) {
		if i >= len(data) {
			return 0, false
		}
		if data[i]&0x80 == 0 {
			n := int(data[i])
			i++
			return n, true
		}
		if i+4 > len(data) {
			return 0, false
		}
		n := int(binary.BigEndian.Uint32(data[i:i+4]) & 0x7fffffff)
		i += 4
		return n, true
	}
	for i < len(data) {
		kLen, ok := readLen()
		if !ok {
			break
		}
		vLen, ok := readLen()
		if !ok || i+kLen+vLen > len(data) {
			break
		}
		k := string(data[i : i+kLen])
		i += kLen
		v := string(data[i : i+vLen])
		i += vLen
		out[k] = v
	}
	return out
}
