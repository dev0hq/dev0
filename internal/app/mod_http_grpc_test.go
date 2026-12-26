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

func TestHTTPAPIGRPCv2ParseAndStream(t *testing.T) {
	const proto = "syntax = \"proto3\"; package demo; message Msg { string text = 1; } service S { rpc Watch(Msg) returns (stream Msg); }"
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		f, _ := httpclient.EncodeGRPCFrame(false, []byte{0x0a, 0x02, 'h', 'i'})
		_, _ = w.Write(f)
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

	sum, err := m.api.ParseGRPCProtoSchema(proto)
	if err != nil {
		t.Fatalf("ParseGRPCProtoSchema: %v", err)
	}
	if sum.Package != "demo" || len(sum.Services) != 1 || !sum.Services[0].Methods[0].ServerStreaming {
		t.Fatalf("unexpected schema summary: %+v", sum)
	}
	streamRes, err := m.api.InvokeGRPCServerStream(httpclient.GRPCStreamRequest{
		Target:      srv.URL,
		Service:     "demo.S",
		Method:      "Watch",
		SkipVerify:  true,
		ProtoSchema: proto,
		InputType:   "Msg",
		OutputType:  "Msg",
		PayloadFmt:  "json",
		Payload:     `{"text":"go"}`,
		MaxMessages: 5,
	})
	if err != nil {
		t.Fatalf("InvokeGRPCServerStream: %v", err)
	}
	if streamRes.FrameCount != 2 || streamRes.Frames[0].DecodedJSON["text"] != "hi" {
		t.Fatalf("unexpected stream result: %+v", streamRes)
	}
}
