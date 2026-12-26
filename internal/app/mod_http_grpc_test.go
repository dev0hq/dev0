package app

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dev0hq/dev0/internal/httpclient"
)

func TestHTTPAPIGRPCUnaryAndSSRFGuard(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		f, _ := httpclient.EncodeGRPCFrame(false, []byte{0x0a, 0x02, 'o', 'k'})
		_, _ = w.Write(f)
		w.Header().Set("Grpc-Status", "0")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	m := NewHTTPModule()
	if err := m.Init(Deps{}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	if _, err := m.api.InvokeGRPCUnary(httpclient.GRPCUnaryRequest{
		Target:  "grpcs://169.254.169.254:443",
		Service: "meta.Svc",
		Method:  "Get",
	}); err == nil {
		t.Fatal("expected metadata IP blocked by netguard")
	}

	resp, err := m.api.InvokeGRPCUnary(httpclient.GRPCUnaryRequest{
		Target:     srv.URL,
		Service:    "acme.Ping",
		Method:     "Do",
		SkipVerify: true,
	})
	if err != nil {
		t.Fatalf("InvokeGRPCUnary: %v", err)
	}
	if resp.GRPCStatus != 0 || resp.PayloadBytes != 4 {
		t.Fatalf("unexpected gRPC response: %+v", resp)
	}
}
