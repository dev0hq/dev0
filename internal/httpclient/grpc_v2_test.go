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

	// Exact maxMsgs match must NOT report truncated.
	exact, err := InvokeGRPCServerStream(context.Background(), GRPCStreamRequest{
		Target:      srv.URL,
		Service:     "acme.v2.EchoService",
		Method:      "StreamEcho",
		SkipVerify:  true,
		MaxMessages: 5,
		ProtoSchema: testProtoV2,
		OutputType:  "EchoRequest",
	}, nil, nil)
	if err != nil {
		t.Fatalf("InvokeGRPCServerStream exact: %v", err)
	}
	if exact.FrameCount != 5 || exact.Truncated {
		t.Fatalf("expected 5 frames with truncated=false, got count=%d trunc=%v", exact.FrameCount, exact.Truncated)
	}
}

func TestGRPCProtoSignedPackedAndUnarySchema(t *testing.T) {
	const protoSrc = `
syntax = "proto3";
package acme.v2;
message Numbers {
  int32 i32 = 1;
  sfixed32 sf32 = 2;
  repeated int32 packed_i32 = 3;
  repeated sint32 packed_s32 = 4;
}
`
	schema, err := ParseProtoSchema(protoSrc)
	if err != nil {
		t.Fatal(err)
	}
	// Construct wire bytes with negative int32, negative sfixed32, and packed repeated fields.
	neg42, neg9, neg1 := int64(-42), int32(-9), int64(-1)
	var wire []byte
	wire = append(wire, encodeProtoVarintField(1, uint64(neg42))...)
	wire = append(wire, encodeProtoFixed32Field(2, uint32(neg9))...)
	var p3 []byte
	p3 = append(p3, encodeProtoVarint(uint64(neg1))...)
	p3 = append(p3, encodeProtoVarint(7)...)
	wire = append(wire, encodeProtoBytesField(3, p3)...)
	var p4 []byte
	p4 = append(p4, encodeProtoVarint(zigzagEncode64(-3))...)
	p4 = append(p4, encodeProtoVarint(zigzagEncode64(5))...)
	wire = append(wire, encodeProtoBytesField(4, p4)...)

	dec, err := DecodeProtoWireWithSchema(schema, "Numbers", wire)
	if err != nil {
		t.Fatalf("DecodeProtoWireWithSchema: %v", err)
	}
	if dec["i32"] != int64(-42) || dec["sf32"] != int64(-9) {
		t.Fatalf("unexpected signed fields: %+v", dec)
	}
	pi32, _ := dec["packed_i32"].([]any)
	ps32, _ := dec["packed_s32"].([]any)
	if len(pi32) != 2 || pi32[0] != int64(-1) || pi32[1] != int64(7) {
		t.Fatalf("unexpected packed_i32: %#v", dec["packed_i32"])
	}
	if len(ps32) != 2 || ps32[0] != int64(-3) || ps32[1] != int64(5) {
		t.Fatalf("unexpected packed_s32: %#v", dec["packed_s32"])
	}

	// Unary call round-trip with protoSchema / inputType / outputType.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/grpc")
		w.Header().Set("Grpc-Status", "0")
		f, _ := EncodeGRPCFrame(false, wire)
		_, _ = w.Write(f)
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	srv.StartTLS()
	defer srv.Close()

	ures, err := InvokeGRPCUnary(context.Background(), GRPCUnaryRequest{
		Target:      srv.URL,
		Service:     "acme.v2.NumService",
		Method:      "Echo",
		SkipVerify:  true,
		PayloadFmt:  "json",
		Payload:     `{"i32":-42}`,
		ProtoSchema: protoSrc,
		InputType:   "Numbers",
		OutputType:  "Numbers",
	}, nil)
	if err != nil {
		t.Fatalf("InvokeGRPCUnary: %v", err)
	}
	if ures.DecodedJSON["i32"] != int64(-42) {
		t.Fatalf("expected unary decodedJson.i32=-42, got %+v", ures.DecodedJSON)
	}
}
