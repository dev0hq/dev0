package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestProxyUpstreamLocalCAAndHTTP2Toggle(t *testing.T) {
	// Start a local HTTPS upstream with a self-signed cert.
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Upstream-Proto", r.Proto)
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
	}))
	upstream.EnableHTTP2 = true
	upstream.StartTLS()
	defer upstream.Close()

	u, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse upstream port: %v", err)
	}
	caDER := upstream.TLS.Certificates[0].Certificate[0]
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	if _, err := x509.ParseCertificate(caDER); err != nil {
		t.Fatalf("parse upstream cert: %v", err)
	}

	// Invalid CA PEM fails closed.
	if _, err := NewServer(ServerConfig{
		HTTPAddr:      "127.0.0.1:0",
		UpstreamCAPEM: []byte("not-a-pem"),
	}); err == nil {
		t.Fatal("expected invalid UpstreamCAPEM to return error")
	}

	// With UpstreamCAPEM + ForceAttemptHTTP2, path-route https:// upstream succeeds.
	srv, err := NewServer(ServerConfig{
		HTTPAddr:          "127.0.0.1:0",
		ForceAttemptHTTP2: true,
		UpstreamCAPEM:     caPEM,
		Routes: []Route{
			{
				Domain: "api.test",
				PathRoutes: []PathRoute{
					{
						Prefix:      "/v2",
						ProxyPort:   port,
						BindAddress: "127.0.0.1",
						Target:      "https://127.0.0.1:" + u.Port(),
						StripPrefix: false,
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if !srv.tr.ForceAttemptHTTP2 {
		t.Fatal("expected ForceAttemptHTTP2=true on proxy transport")
	}
	if srv.tr.TLSClientConfig == nil || srv.tr.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("expected TLS 1.2+ RootCAs config on proxy transport, got %+v", srv.tr.TLSClientConfig)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop(context.Background()) }()

	req, _ := http.NewRequest(http.MethodGet, "http://"+srv.HTTPAddr()+"/v2/ping", nil)
	req.Host = "api.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET through proxy: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "ok:/v2/ping") {
		t.Fatalf("unexpected proxy response: status=%d body=%q", resp.StatusCode, string(body))
	}
}
