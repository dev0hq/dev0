package proxy

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseFastCGIAddr(t *testing.T) {
	tests := []struct {
		name    string
		addr    string
		wantNet string
		wantDst string
		wantUDS bool
		wantErr bool
	}{
		{name: "tcp host port", addr: "127.0.0.1:9000", wantNet: "tcp", wantDst: "127.0.0.1:9000", wantUDS: false},
		{name: "unix scheme", addr: "unix:///run/php/php8.4-fpm.sock", wantNet: "unix", wantDst: "/run/php/php8.4-fpm.sock", wantUDS: true},
		{name: "unix absolute path", addr: "/tmp/php-fpm.sock", wantNet: "unix", wantDst: "/tmp/php-fpm.sock", wantUDS: true},
		{name: "empty rejected", addr: "   ", wantErr: true},
		{name: "control char rejected", addr: "unix:///tmp/php\x00.sock", wantErr: true},
		{name: "relative unix rejected", addr: "unix://php.sock", wantErr: true},
		{name: "traversal rejected", addr: "unix:///tmp/../evil.sock", wantErr: true},
		{name: "root rejected", addr: "unix:///", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			netw, dst, isUnix, err := ParseFastCGIAddr(tc.addr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseFastCGIAddr(%q) expected error, got (%q, %q, %v)", tc.addr, netw, dst, isUnix)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseFastCGIAddr(%q) unexpected error: %v", tc.addr, err)
			}
			if netw != tc.wantNet || dst != tc.wantDst || isUnix != tc.wantUDS {
				t.Fatalf("ParseFastCGIAddr(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.addr, netw, dst, isUnix, tc.wantNet, tc.wantDst, tc.wantUDS)
			}
		})
	}
}

func TestRouteNormalizePHPSocket(t *testing.T) {
	rt, err := NewRouteTable(Route{
		Domain:    "unix.test",
		Runtime:   "php",
		DocRoot:   t.TempDir(),
		PHPSocket: "/var/run/php-fpm.sock",
	})
	if err != nil {
		t.Fatalf("NewRouteTable valid phpSocket: %v", err)
	}
	got, ok := rt.Lookup("unix.test")
	if !ok {
		t.Fatal("expected route lookup to succeed")
	}
	if got.PHPSocket != "unix:///var/run/php-fpm.sock" {
		t.Fatalf("PHPSocket = %q, want unix:///var/run/php-fpm.sock", got.PHPSocket)
	}
	if _, err := NewRouteTable(Route{Domain: "bad.test", PHPSocket: "127.0.0.1:9000"}); err == nil {
		t.Fatal("expected TCP address in phpSocket to be rejected")
	}
	if _, err := NewRouteTable(Route{Domain: "trav.test", PHPSocket: "unix:///tmp/../evil.sock"}); err == nil {
		t.Fatal("expected traversal phpSocket to be rejected")
	}
}

func TestServerH2CAndGRPCWebProxying(t *testing.T) {
	// Start a cleartext HTTP/2 (h2c) upstream using Go stdlib http.Protocols.
	upProtos := new(http.Protocols)
	upProtos.SetHTTP1(true)
	upProtos.SetUnencryptedHTTP2(true)

	upLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen upstream: %v", err)
	}
	defer func() { _ = upLn.Close() }()

	upPort := upLn.Addr().(*net.TCPAddr).Port
	upSrv := &http.Server{
		Protocols: upProtos,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Upstream-Proto", r.Proto)
			w.Header().Set("X-Upstream-TE", r.Header.Get("TE"))
			if isGRPCWebContentType(r.Header.Get("Content-Type")) {
				w.Header().Set("Content-Type", "application/grpc-web+proto")
				w.Header().Add("Trailer", "Grpc-Status")
				w.Header().Add("Trailer", "Grpc-Message")
				body, _ := io.ReadAll(r.Body)
				// Echo frame back followed by gRPC-Web trailers via HTTP/2 TrailerPrefix.
				_, _ = w.Write(body)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				w.Header().Set(http.TrailerPrefix+"Grpc-Status", "0")
				w.Header().Set(http.TrailerPrefix+"Grpc-Message", "ok")
				return
			}
			_, _ = w.Write([]byte("h2c-ok:" + r.Proto))
		}),
	}
	go func() { _ = upSrv.Serve(upLn) }()
	defer func() { _ = upSrv.Close() }()

	srv, err := NewServer(ServerConfig{
		HTTPAddr:  "127.0.0.1:0",
		EnableH2C: true,
		Routes: []Route{
			{
				Domain:    "grpc.test",
				ProxyPort: upPort,
				H2C:       true,
			},
			{
				Domain: "api.test",
				PathRoutes: []PathRoute{
					{Prefix: "/grpc", ProxyPort: upPort, StripPrefix: true, H2C: true},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer stopCancel()
		_ = srv.Stop(stopCtx)
	}()

	proxyAddr := srv.HTTPAddr()

	// 1. Client HTTP/1.1 -> Proxy -> h2c (HTTP/2) upstream.
	client := &http.Client{Timeout: 5 * time.Second}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+proxyAddr+"/hello", nil)
	req.Host = "grpc.test"
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET h2c route: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, string(body))
	}
	if got := resp.Header.Get("X-Upstream-Proto"); got != "HTTP/2.0" {
		t.Fatalf("X-Upstream-Proto = %q, want HTTP/2.0 (body=%q)", got, string(body))
	}

	// 2. Client gRPC-Web request through PathRoute with StripPrefix & H2C -> HTTP/2 upstream.
	frame := make([]byte, 5+4)
	frame[0] = 0 // uncompressed
	binary.BigEndian.PutUint32(frame[1:5], 4)
	copy(frame[5:], []byte("ping"))
	gReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+proxyAddr+"/grpc/echo.Service/Ping", bytes.NewReader(frame))
	gReq.Host = "api.test"
	gReq.Header.Set("Content-Type", "application/grpc-web+proto")
	gResp, err := client.Do(gReq)
	if err != nil {
		t.Fatalf("POST grpc-web route: %v", err)
	}
	gBody, _ := io.ReadAll(gResp.Body)
	_ = gResp.Body.Close()
	if gResp.StatusCode != http.StatusOK {
		t.Fatalf("grpc-web status = %d", gResp.StatusCode)
	}
	if gResp.Header.Get("X-Upstream-Proto") != "HTTP/2.0" {
		t.Fatalf("grpc-web upstream proto = %q, want HTTP/2.0", gResp.Header.Get("X-Upstream-Proto"))
	}
	if !strings.EqualFold(gResp.Header.Get("X-Upstream-TE"), "trailers") {
		t.Fatalf("grpc-web upstream TE = %q, want trailers", gResp.Header.Get("X-Upstream-TE"))
	}
	if !bytes.Equal(gBody, frame) {
		t.Fatalf("grpc-web echoed body mismatch: got %x want %x", gBody, frame)
	}
	if gResp.Trailer.Get("Grpc-Status") != "0" {
		t.Fatalf("grpc-web Grpc-Status trailer = %q, want 0", gResp.Trailer.Get("Grpc-Status"))
	}

	// 3. Client h2c prior-knowledge -> Proxy (EnableH2C: true) -> h2c upstream.
	h2cClientProtos := new(http.Protocols)
	h2cClientProtos.SetHTTP1(false)
	h2cClientProtos.SetUnencryptedHTTP2(true)
	h2cClient := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Protocols: h2cClientProtos},
	}
	hReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+proxyAddr+"/h2c", nil)
	hReq.Host = "grpc.test:" + strconv.Itoa(srv.httpLn.Addr().(*net.TCPAddr).Port)
	hResp, err := h2cClient.Do(hReq)
	if err != nil {
		t.Fatalf("h2c client -> proxy: %v", err)
	}
	hBody, _ := io.ReadAll(hResp.Body)
	_ = hResp.Body.Close()
	if hResp.ProtoMajor != 2 || hResp.StatusCode != http.StatusOK {
		t.Fatalf("h2c client got proto=%s status=%d body=%s", hResp.Proto, hResp.StatusCode, string(hBody))
	}
}
