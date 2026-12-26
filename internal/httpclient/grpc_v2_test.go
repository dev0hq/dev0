package httpclient

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

const testProtoV2 = `
syntax = "proto3";
package acme.v2;

enum Status {
  STATUS_UNKNOWN = 0;
  STATUS_OK = 1;
}

message Tag {
  string key = 1;
}

message EchoRequest {
  string user_name = 1;
  sint32 delta = 2;
  Status status = 3;
  repeated Tag tags = 4;
}

service EchoService {
  rpc StreamEcho(EchoRequest) returns (stream EchoRequest);
}
`

func TestGRPCProtoSchemaRoundTrip(t *testing.T) {
	schema, err := ParseProtoSchema(testProtoV2)
	if err != nil {
		t.Fatalf("ParseProtoSchema: %v", err)
	}
	if schema.Package != "acme.v2" || len(schema.Services) != 1 || !schema.Services[0].Methods[0].ServerStreaming {
		t.Fatalf("unexpected parsed schema: %+v", schema.Summary())
	}

	raw, err := EncodeProtoJSONWithSchema(schema, "EchoRequest", `{
		"userName": "alice",
		"delta": -7,
		"status": "STATUS_OK",
		"tags": [{"key": "v9"}, {"key": "grpc"}]
	}`)
	if err != nil {
		t.Fatalf("EncodeProtoJSONWithSchema: %v", err)
	}
	decoded, err := DecodeProtoWireWithSchema(schema, "EchoRequest", raw)
	if err != nil {
		t.Fatalf("DecodeProtoWireWithSchema: %v", err)
	}
	if decoded["user_name"] != "alice" || decoded["delta"] != int64(-7) || decoded["status"] != "STATUS_OK" {
		t.Fatalf("unexpected decoded JSON: %+v", decoded)
	}
	tags, ok := decoded["tags"].([]any)
	if !ok || len(tags) != 2 {
		t.Fatalf("expected 2 repeated tags, got %#v", decoded["tags"])
	}
}

func TestGRPCServerStreamBoundedAndSSRF(t *testing.T) {
	schema, err := ParseProtoSchema(testProtoV2)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Trailer", "Grpc-Status")
		for i := 0; i < 5; i++ {
			msg, _ := EncodeProtoJSONWithSchema(schema, "EchoRequest", `{"user_name":"tick","status":"STATUS_OK"}`)
			f, _ := EncodeGRPCFrame(false, msg)
			_, _ = w.Write(f)
		}
		w.Header().Set("Grpc-Status", "0")
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	if _, err := InvokeGRPCServerStream(context.Background(), GRPCStreamRequest{
		Target:  "grpcs://169.254.169.254:443",
		Service: "acme.v2.EchoService",
		Method:  "StreamEcho",
	}, nil, nil); err == nil {
		t.Fatal("expected metadata IP blocked by netguard")
	}

	var streamed int
	res, err := InvokeGRPCServerStream(context.Background(), GRPCStreamRequest{
		Target:      srv.URL,
		Service:     "acme.v2.EchoService",
		Method:      "StreamEcho",
		SkipVerify:  true,
		MaxMessages: 3,
		PayloadFmt:  "json",
		Payload:     `{"userName":"go"}`,
		ProtoSchema: testProtoV2,
		InputType:   "EchoRequest",
		OutputType:  "EchoRequest",
	}, func(f GRPCStreamFrame) {
		streamed++
	}, nil)
	if err != nil {
		t.Fatalf("InvokeGRPCServerStream: %v", err)
	}
	if res.FrameCount != 3 || streamed != 3 || !res.Truncated {
		t.Fatalf("expected 3 bounded frames (truncated=true), got count=%d streamed=%d trunc=%v", res.FrameCount, streamed, res.Truncated)
	}
	if res.Frames[0].DecodedJSON["user_name"] != "tick" {
		t.Fatalf("expected schema-decoded frame JSON, got %+v", res.Frames[0].DecodedJSON)
	}
}
