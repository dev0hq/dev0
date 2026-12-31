//go:build !windows

package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"io"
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
)

func shortUnixSocketPath(t *testing.T, name string) string {
	t.Helper()
	cand := filepath.Join(t.TempDir(), name)
	if len(cand) <= 90 {
		return cand
	}
	dir, err := os.MkdirTemp("/tmp", "d0fcgi-")
	if err != nil {
		t.Fatalf("MkdirTemp /tmp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, name)
}

type mockFCGIRequest struct {
	Params map[string]string
	Body   []byte
}

type mockFCGIServer struct {
	ln           net.Listener
	network      string
	addr         string
	handler      func(mockFCGIRequest) (status string, contentType string, body []byte)
	acceptCount  atomic.Int64
	requestCount atomic.Int64
	mu           sync.Mutex
	conns        map[net.Conn]struct{}
	closed       atomic.Bool
	wg           sync.WaitGroup
}

func startMockFCGIServer(t *testing.T, network, addr string, handler func(mockFCGIRequest) (string, string, []byte)) *mockFCGIServer {
	t.Helper()
	ln, err := net.Listen(network, addr)
	if err != nil {
		t.Fatalf("listen %s %s: %v", network, addr, err)
	}
	s := &mockFCGIServer{
		ln:      ln,
		network: network,
		addr:    ln.Addr().String(),
		handler: handler,
		conns:   make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	t.Cleanup(s.close)
	return s
}

func (s *mockFCGIServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.closed.Load() {
				return
			}
			return
		}
		s.acceptCount.Add(1)
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *mockFCGIServer) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	for {
		var (
			reqID     uint16
			keepConn  bool
			paramsBuf bytes.Buffer
			stdinBuf  bytes.Buffer
			gotBegin  bool
		)
		for {
			rec, err := DecodeFCGIRecord(conn)
			if err != nil {
				return
			}
			switch rec.Type {
			case fcgiBeginRequest:
				reqID = rec.RequestID
				if len(rec.Content) >= 3 {
					keepConn = rec.Content[2]&fcgiKeepConn != 0
				}
				gotBegin = true
			case fcgiParams:
				if len(rec.Content) > 0 {
					paramsBuf.Write(rec.Content)
				}
			case fcgiStdin:
				if len(rec.Content) > 0 {
					stdinBuf.Write(rec.Content)
					continue
				}
				if gotBegin {
					goto respond
				}
			}
		}
	respond:
		s.requestCount.Add(1)
		params := decodeFCGIParamsTest(paramsBuf.Bytes())
		status, contentType, body := s.handler(mockFCGIRequest{Params: params, Body: stdinBuf.Bytes()})
		if status == "" {
			status = "200 OK"
		}
		if contentType == "" {
			contentType = "text/plain"
		}
		var resp bytes.Buffer
		resp.WriteString("Status: " + status + "\r\n")
		resp.WriteString("Content-Type: " + contentType + "\r\n\r\n")
		resp.Write(body)
		if err := writeFCGIStream(conn, fcgiStdout, reqID, resp.Bytes()); err != nil {
			return
		}
		var end [8]byte
		binary.BigEndian.PutUint32(end[0:4], 0)
		end[4] = fcgiRequestComplete
		if err := EncodeFCGIRecord(conn, FCGIRecord{Type: fcgiEndRequest, RequestID: reqID, Content: end[:]}); err != nil {
			return
		}
		if !keepConn {
			return
		}
	}
}

func (s *mockFCGIServer) dropActiveConns() {
	s.mu.Lock()
	list := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		list = append(list, c)
	}
	clear(s.conns)
	s.mu.Unlock()
	for _, c := range list {
		_ = c.Close()
	}
}

func (s *mockFCGIServer) close() {
	if s.closed.CompareAndSwap(false, true) {
		_ = s.ln.Close()
		s.dropActiveConns()
	}
	s.wg.Wait()
}

func newLoopbackH2Client(serverName string) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // self-signed test cert
				ServerName:         serverName,
				NextProtos:         []string{"h2", "http/1.1"},
			},
			ForceAttemptHTTP2: true,
		},
	}
}

func TestProxyHTTPSAndHTTP2OverUnixSocketFastCGI(t *testing.T) {
	dir := t.TempDir()
	docRoot := filepath.Join(dir, "public")
	staticDir := filepath.Join(docRoot, "static")
	if err := os.MkdirAll(staticDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(docRoot, "index.php"), []byte("<?php echo 'ok';"))
	writeTestFile(t, filepath.Join(staticDir, "hello.txt"), []byte("static-asset-ok"))
	writeTestFile(t, filepath.Join(docRoot, ".env"), []byte("SECRET=nope"))
	writeTestFile(t, filepath.Join(dir, "secret.txt"), []byte("outside-docroot"))
	certFile, keyFile := writeSelfSignedCert(t, dir, "phpunix.test", "101")

	sockPath := shortUnixSocketPath(t, "fpm.sock")
	fpm := startMockFCGIServer(t, "unix", sockPath, func(r mockFCGIRequest) (string, string, []byte) {
		payload, _ := json.Marshal(map[string]any{
			"params": r.Params,
			"body":   string(r.Body),
		})
		return "200 OK", "application/json", payload
	})

	srv, err := NewServer(ServerConfig{
		HTTPSAddr:         "127.0.0.1:0",
		FastCGIKeepAlive:  true,
		ForceAttemptHTTP2: true,
		Routes: []Route{{
			Domain:     "phpunix.test",
			DocRoot:    docRoot,
			Runtime:    "php",
			PHPSocket:  "unix://" + sockPath,
			TLSEnabled: true,
			CertFile:   certFile,
			KeyFile:    keyFile,
		}},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(ctx) }()

	client := newLoopbackH2Client("phpunix.test")
	defer client.CloseIdleConnections()
	baseURL := "https://" + srv.HTTPSAddr()

	// 1. Direct PHP script over HTTPS/HTTP2 -> unix:// FastCGI.
	req1, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/index.php?a=1", nil)
	req1.Host = "phpunix.test"
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatalf("GET /index.php: %v", err)
	}
	var echoed1 struct {
		Params map[string]string `json:"params"`
		Body   string            `json:"body"`
	}
	if err := json.NewDecoder(resp1.Body).Decode(&echoed1); err != nil {
		_ = resp1.Body.Close()
		t.Fatalf("decode response 1: %v", err)
	}
	_ = resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || resp1.ProtoMajor != 2 {
		t.Fatalf("GET /index.php status=%d proto=%d", resp1.StatusCode, resp1.ProtoMajor)
	}
	if !strings.HasSuffix(echoed1.Params["SCRIPT_FILENAME"], "index.php") || echoed1.Params["QUERY_STRING"] != "a=1" || echoed1.Params["HTTPS"] != "on" {
		t.Fatalf("unexpected FastCGI params: %+v", echoed1.Params)
	}

	// 2. Front-controller fallback /users/42/profile -> /index.php.
	req2, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/users/42/profile", nil)
	req2.Host = "phpunix.test"
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatalf("GET /users/42/profile: %v", err)
	}
	var echoed2 struct {
		Params map[string]string `json:"params"`
	}
	_ = json.NewDecoder(resp2.Body).Decode(&echoed2)
	_ = resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || echoed2.Params["REQUEST_URI"] != "/users/42/profile" {
		t.Fatalf("front-controller mismatch: status=%d params=%+v", resp2.StatusCode, echoed2.Params)
	}

	// 3. POST body streamed through FastCGI STDIN.
	req3, _ := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/submit", strings.NewReader("hello-unix-fcgi"))
	req3.Host = "phpunix.test"
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatalf("POST /api/submit: %v", err)
	}
	var echoed3 struct {
		Body string `json:"body"`
	}
	_ = json.NewDecoder(resp3.Body).Decode(&echoed3)
	_ = resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK || echoed3.Body != "hello-unix-fcgi" {
		t.Fatalf("POST body mismatch: status=%d body=%q", resp3.StatusCode, echoed3.Body)
	}

	fcgiReqsBeforeStatic := fpm.requestCount.Load()

	// 4. Static asset served directly without hitting FastCGI.
	reqStatic, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/static/hello.txt", nil)
	reqStatic.Host = "phpunix.test"
	respStatic, err := client.Do(reqStatic)
	if err != nil {
		t.Fatalf("GET /static/hello.txt: %v", err)
	}
	staticBody, _ := io.ReadAll(respStatic.Body)
	_ = respStatic.Body.Close()
	if respStatic.StatusCode != http.StatusOK || string(staticBody) != "static-asset-ok" {
		t.Fatalf("static asset resp: status=%d body=%q", respStatic.StatusCode, string(staticBody))
	}

	// 5. .env and traversal rejected without hitting FastCGI.
	for _, blockedPath := range []string{"/.env", "/../secret.txt"} {
		bReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+blockedPath, nil)
		bReq.Host = "phpunix.test"
		bResp, bErr := client.Do(bReq)
		if bErr != nil {
			t.Fatalf("GET %s: %v", blockedPath, bErr)
		}
		_ = bResp.Body.Close()
		if bResp.StatusCode != http.StatusForbidden && bResp.StatusCode != http.StatusNotFound {
			t.Fatalf("expected 403/404 for %s, got %d", blockedPath, bResp.StatusCode)
		}
	}
	if fpm.requestCount.Load() != fcgiReqsBeforeStatic {
		t.Fatalf("expected static/.env/traversal not to invoke FastCGI: before=%d after=%d", fcgiReqsBeforeStatic, fpm.requestCount.Load())
	}
}

func TestFCGIClientUnixSocketKeepAlivePoolingAndRecovery(t *testing.T) {
	dir := t.TempDir()
	docRoot := filepath.Join(dir, "public")
	scriptPath := filepath.Join(docRoot, "index.php")
	writeTestFile(t, scriptPath, []byte("<?php echo 'ok';"))
	sockPath := shortUnixSocketPath(t, "pool.sock")
	addr := "unix://" + sockPath

	fpm := startMockFCGIServer(t, "unix", sockPath, func(_ mockFCGIRequest) (string, string, []byte) {
		return "200 OK", "text/plain", []byte("pooled-ok")
	})
	client := &FCGIClient{KeepAlive: true, MaxIdleConns: 2}
	defer func() { _ = client.Close() }()

	for range 5 {
		req := httptest.NewRequest(http.MethodGet, "http://pool.test/index.php", nil)
		rec := httptest.NewRecorder()
		if _, _, err := client.ServeHTTP(rec, req, addr, docRoot, scriptPath, "/index.php", ""); err != nil {
			t.Fatalf("ServeHTTP pooled: %v", err)
		}
		if rec.Code != http.StatusOK || rec.Body.String() != "pooled-ok" {
			t.Fatalf("unexpected response: code=%d body=%q", rec.Code, rec.Body.String())
		}
	}
	if fpm.acceptCount.Load() != 1 || fpm.requestCount.Load() != 5 || client.IdleCount(addr) != 1 {
		t.Fatalf("expected 1 reused conn across 5 reqs: accepts=%d reqs=%d idle=%d",
			fpm.acceptCount.Load(), fpm.requestCount.Load(), client.IdleCount(addr))
	}

	// Simulate php-fpm worker restart closing idle Unix socket; next request must redial seamlessly.
	fpm.dropActiveConns()
	time.Sleep(25 * time.Millisecond)

	req6 := httptest.NewRequest(http.MethodGet, "http://pool.test/index.php", nil)
	rec6 := httptest.NewRecorder()
	if _, _, err := client.ServeHTTP(rec6, req6, addr, docRoot, scriptPath, "/index.php", ""); err != nil {
		t.Fatalf("ServeHTTP after drop: %v", err)
	}
	if rec6.Code != http.StatusOK || fpm.acceptCount.Load() != 2 || fpm.requestCount.Load() != 6 {
		t.Fatalf("expected seamless redial: code=%d accepts=%d reqs=%d",
			rec6.Code, fpm.acceptCount.Load(), fpm.requestCount.Load())
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client.Close: %v", err)
	}
	if client.IdleCount("") != 0 {
		t.Fatalf("expected 0 idle conns after Close, got %d", client.IdleCount(""))
	}
}

func TestProxyConcurrentH2ReloadRoutesTCPAndUnixFastCGI(t *testing.T) {
	dir := t.TempDir()
	docRoot := filepath.Join(dir, "public")
	writeTestFile(t, filepath.Join(docRoot, "index.php"), []byte("<?php echo 'ok';"))
	certFile, keyFile := writeSelfSignedCert(t, dir, "switch.test", "202")
	sockPath := shortUnixSocketPath(t, "switch.sock")

	startMockFCGIServer(t, "unix", sockPath, func(_ mockFCGIRequest) (string, string, []byte) {
		return "200 OK", "text/plain", []byte("backend:unix")
	})
	tcpFPM := startMockFCGIServer(t, "tcp", "127.0.0.1:0", func(_ mockFCGIRequest) (string, string, []byte) {
		return "200 OK", "text/plain", []byte("backend:tcp")
	})
	tcpPort := tcpFPM.ln.Addr().(*net.TCPAddr).Port

	unixRoute := Route{
		Domain:     "switch.test",
		DocRoot:    docRoot,
		Runtime:    "php",
		PHPSocket:  "unix://" + sockPath,
		TLSEnabled: true,
		CertFile:   certFile,
		KeyFile:    keyFile,
	}
	tcpRoute := Route{
		Domain:     "switch.test",
		DocRoot:    docRoot,
		Runtime:    "php",
		PHPPort:    tcpPort,
		TLSEnabled: true,
		CertFile:   certFile,
		KeyFile:    keyFile,
	}

	srv, err := NewServer(ServerConfig{
		HTTPSAddr:         "127.0.0.1:0",
		FastCGIKeepAlive:  true,
		ForceAttemptHTTP2: true,
		Routes:            []Route{unixRoute},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(ctx) }()

	client := newLoopbackH2Client("switch.test")
	defer client.CloseIdleConnections()
	targetURL := "https://" + srv.HTTPSAddr() + "/index.php"

	doReq := func() (string, int, error) {
		req, rErr := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if rErr != nil {
			return "", 0, rErr
		}
		req.Host = "switch.test"
		resp, dErr := client.Do(req)
		if dErr != nil {
			return "", 0, dErr
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return string(b), resp.ProtoMajor, http.ErrAbortHandler
		}
		return string(b), resp.ProtoMajor, nil
	}

	var (
		wg       sync.WaitGroup
		stopCh   = make(chan struct{})
		sawUnix  atomic.Bool
		sawTCP   atomic.Bool
		errCount atomic.Int64
		firstErr atomic.Value
	)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stopCh:
					return
				default:
					body, proto, rErr := doReq()
					if rErr != nil || proto != 2 || (body != "backend:unix" && body != "backend:tcp") {
						errCount.Add(1)
						firstErr.CompareAndSwap(nil, "body="+body+" proto="+string(rune('0'+proto))+" err="+errString(rErr))
						return
					}
					if body == "backend:unix" {
						sawUnix.Store(true)
					} else {
						sawTCP.Store(true)
					}
				}
			}
		}()
	}

	for i := range 10 {
		route := unixRoute
		if i%2 == 0 {
			route = tcpRoute
		}
		if err := srv.Reload([]Route{route}); err != nil {
			close(stopCh)
			wg.Wait()
			t.Fatalf("ReloadRoutes(%d): %v", i, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(stopCh)
	wg.Wait()
	if errCount.Load() > 0 {
		t.Fatalf("concurrent H2 reload errors (%d): %v", errCount.Load(), firstErr.Load())
	}
	if !sawUnix.Load() || !sawTCP.Load() {
		t.Fatalf("expected both unix and tcp responses during reload: unix=%v tcp=%v", sawUnix.Load(), sawTCP.Load())
	}

	// Verify deterministic routing after final switch to each backend.
	if err := srv.Reload([]Route{tcpRoute}); err != nil {
		t.Fatal(err)
	}
	if body, proto, err := doReq(); err != nil || proto != 2 || body != "backend:tcp" {
		t.Fatalf("post-reload tcp mismatch: body=%q proto=%d err=%v", body, proto, err)
	}
	if err := srv.Reload([]Route{unixRoute}); err != nil {
		t.Fatal(err)
	}
	if body, proto, err := doReq(); err != nil || proto != 2 || body != "backend:unix" {
		t.Fatalf("post-reload unix mismatch: body=%q proto=%d err=%v", body, proto, err)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
