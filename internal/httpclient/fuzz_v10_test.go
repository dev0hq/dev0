package httpclient

import "testing"

func FuzzGRPCProtoSchema(f *testing.F) {
	f.Add(`syntax = "proto3"; package acme.v1; enum Status { STATUS_UNSPECIFIED = 0; STATUS_OK = 1; } message Req { string name = 1; int64 id = 2; oneof kind { string email = 3; int32 code = 4; } } service Greeter { rpc SayHello (Req) returns (Req); }`, "acme.v1.Req", `{"name":"dev0","id":7}`)
	f.Add(`syntax = "proto3"; message Empty {} service S { rpc Call(stream Empty) returns (stream Empty); }`, "Empty", `{}`)
	f.Add(`message { } enum { } service { }`, "M", `{}`)
	f.Add(`option go_package = "example.com/foo//bar"; message X { string s = 1; }`, "X", `{"s":"//not-a-comment"}`)

	f.Fuzz(func(t *testing.T, protoSrc, msgType, jsonBody string) {
		if len(protoSrc) > 16384 || len(msgType) > 256 || len(jsonBody) > 8192 {
			return
		}
		schema, err := ParseProtoSchema(protoSrc)
		if err != nil || schema == nil {
			return
		}
		_ = schema.Summary()
		wire, err := EncodeProtoJSONWithSchema(schema, msgType, jsonBody)
		if err != nil {
			return
		}
		_, _ = DecodeProtoWireWithSchema(schema, msgType, wire)
	})
}
