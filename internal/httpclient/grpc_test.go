package httpclient

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestNormalizeGRPCTargetAndSSRF(t *testing.T) {
	u, local, err := NormalizeGRPCTarget("127.0.0.1:50051", true)
	if err != nil || !local || u.Scheme != "http" {
		t.Fatalf("expected loopback h2c allowed, got u=%v local=%v err=%v", u, local, err)
	}
	if _, _, err := NormalizeGRPCTarget("grpc://example.com:50051", true); err == nil {
		t.Fatal("expected plaintext h2c to non-loopback host rejected")
	}
	if _, _, err := NormalizeGRPCTarget("grpcs://user:pass@example.com:443", false); err == nil {
		t.Fatal("expected embedded URL credentials rejected")
	}
	if _, _, err := NormalizeGRPCTarget("ftp://127.0.0.1:21", false); err == nil {
		t.Fatal("expected unsupported scheme rejected")
	}
	if _, err := newGRPCClient(context.Background(), mustParseURL(t, "https://example.com:443"), false, true, grpcTimeoutDuration(5)); err == nil {
		t.Fatal("expected skipVerify rejected for non-local host")
	}
}

func mustParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, _, err := NormalizeGRPCTarget(raw, false)
	if err != nil {
		t.Fatalf("NormalizeGRPCTarget(%q): %v", raw, err)
	}
	return parsed
}

func TestGRPCFrameAndWireRoundTrip(t *testing.T) {
	payload, err := encodeGRPCPayload("json", `{"1":"hello","2":42,"3":{"1":"nested"}}`)
	if err != nil {
		t.Fatalf("encodeGRPCPayload: %v", err)
	}
	frame, err := EncodeGRPCFrame(false, payload)
	if err != nil {
		t.Fatalf("EncodeGRPCFrame: %v", err)
	}
	comp, got, rest, err := DecodeGRPCFrame(frame)
	if err != nil || comp || len(rest) != 0 || string(got) != string(payload) {
		t.Fatalf("DecodeGRPCFrame mismatch: comp=%v err=%v rest=%d", comp, err, len(rest))
	}
	fields, err := DecodeProtoWireFields(got, 0)
	if err != nil || len(fields) != 3 {
		t.Fatalf("DecodeProtoWireFields: len=%d err=%v", len(fields), err)
	}
	if fields[0].String != "hello" || fields[1].Uint64 == nil || *fields[1].Uint64 != 42 {
		t.Fatalf("unexpected decoded fields: %+v", fields)
	}
	if _, _, _, err := DecodeGRPCFrame([]byte{1, 0, 0, 0, 0}); err == nil {
		t.Fatal("expected compressed frame rejected")
	}
}

func TestGRPCReflectionAndUnaryTLS(t *testing.T) {
	// Build FileDescriptorProto for package acme, service Echo, method Say(EchoReq)->EchoResp.
	methodProto := append(encodeProtoBytesField(1, []byte("Say")), encodeProtoBytesField(2, []byte(".acme.EchoReq"))...)
	methodProto = append(methodProto, encodeProtoBytesField(3, []byte(".acme.EchoResp"))...)
	svcProto := append(encodeProtoBytesField(1, []byte("Echo")), encodeProtoBytesField(2, methodProto)...)
	fdProto := append(encodeProtoBytesField(2, []byte("acme")), encodeProtoBytesField(6, svcProto)...)
	fdr := encodeProtoBytesField(1, fdProto)
	fdResp := encodeProtoBytesField(4, fdr)

	svcEntry := encodeProtoBytesField(1, []byte("acme.Echo"))
	listResp := encodeProtoBytesField(6, encodeProtoBytesField(1, svcEntry))

	echoReply := encodeProtoBytesField(1, []byte("pong"))

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status, Grpc-Message")
		w.Header().Set("Authorization", "Bearer top-secret-token")
		body, _ := io.ReadAll(r.Body)
		_, payload, _, err := DecodeGRPCFrame(body)
		if err != nil {
			w.Header().Set("Grpc-Status", "3")
			w.Header().Set("Grpc-Message", err.Error())
			return
		}
		var out []byte
		switch r.URL.Path {
		case grpcReflectionV1Path:
			fields, _ := DecodeProtoWireFields(payload, 0)
			if len(fields) > 0 && fields[0].FieldNumber == 7 {
				out = listResp
			} else {
				out = fdResp
			}
		case "/acme.Echo/Say":
			out = echoReply
		default:
			w.Header().Set("Grpc-Status", "12")
			return
		}
		f, _ := EncodeGRPCFrame(false, out)
		_, _ = w.Write(f)
		w.Header().Set("Grpc-Status", "0")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	redact := func(s string) string { return strings.ReplaceAll(s, "secret", "[REDACTED]") }
	ref, err := ReflectGRPCServices(context.Background(), GRPCReflectionRequest{
		Target:     srv.URL,
		SkipVerify: true,
	}, redact)
	if err != nil {
		t.Fatalf("ReflectGRPCServices: %v", err)
	}
	if ref.ProtocolVersion != "v1" || len(ref.Services) != 1 || len(ref.Services[0].Methods) != 1 {
		t.Fatalf("unexpected reflection result: %+v", ref)
	}
	if ref.Services[0].Methods[0].FullMethod != "/acme.Echo/Say" {
		t.Fatalf("unexpected fullMethod: %q", ref.Services[0].Methods[0].FullMethod)
	}

	resp, err := InvokeGRPCUnary(context.Background(), GRPCUnaryRequest{
		Target:     srv.URL,
		Service:    "acme.Echo",
		Method:     "Say",
		SkipVerify: true,
		PayloadFmt: "json",
		Payload:    `{"1":"ping"}`,
		Metadata:   map[string]string{"authorization": "Bearer abc"},
	}, redact)
	if err != nil {
		t.Fatalf("InvokeGRPCUnary: %v", err)
	}
	if resp.GRPCStatus != 0 || resp.GRPCStatusStr != "OK" {
		t.Fatalf("unexpected status: %+v", resp)
	}
	if resp.Headers["Authorization"] != "[REDACTED]" {
		t.Fatalf("expected Authorization header redacted, got %q", resp.Headers["Authorization"])
	}
	if resp.PayloadBase64 != base64.StdEncoding.EncodeToString(echoReply) {
		t.Fatalf("unexpected payload base64: %q", resp.PayloadBase64)
	}
	if len(resp.DecodedFields) != 1 || resp.DecodedFields[0].String != "pong" {
		t.Fatalf("unexpected decoded reply: %+v", resp.DecodedFields)
	}
}

func TestInvokeGRPCUnaryBlocksPrivateIP(t *testing.T) {
	_, err := InvokeGRPCUnary(context.Background(), GRPCUnaryRequest{
		Target:  "grpcs://169.254.169.254:443",
		Service: "acme.Meta",
		Method:  "Get",
	}, nil)
	if err == nil {
		t.Fatal("expected metadata IP blocked by netguard SSRF rules")
	}
}
