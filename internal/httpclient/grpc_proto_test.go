package httpclient

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"testing"
)

func TestParseProtoSchemaWave0Safety(t *testing.T) {
	// Must not panic on empty message/enum/service names.
	for _, src := range []string{"message {}", "enum {}", "service {}", "message   \n{\n}"} {
		if _, err := ParseProtoSchema(src); err != nil {
			t.Fatalf("ParseProtoSchema(%q) unexpected error: %v", src, err)
		}
	}

	// Must keep // inside quoted option strings and track oneof brace depth without popping enclosing message.
	proto := `
syntax = "proto3";
package acme.v1;
message Item {
  option (doc_url) = "https://example.com/docs";
  string id = 1;
  oneof payload {
    string text = 2;
    bytes raw = 3;
  }
  string after_oneof = 4;
}
`
	schema, err := ParseProtoSchema(proto)
	if err != nil {
		t.Fatalf("ParseProtoSchema: %v", err)
	}
	item, ok := schema.Messages["acme.v1.Item"]
	if !ok {
		t.Fatalf("missing message acme.v1.Item: %+v", schema.Messages)
	}
	if len(item.Fields) != 4 {
		t.Fatalf("expected 4 fields (including oneof + after_oneof), got %d: %+v", len(item.Fields), item.Fields)
	}
}

func TestDecodePackedProtoFieldStringifiesNaNAndInf(t *testing.T) {
	schema := &GRPCProtoSchema{}

	var f32Raw []byte
	for _, v := range []float32{1.5, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], math.Float32bits(v))
		f32Raw = append(f32Raw, b[:]...)
	}
	f32Vals, ok := decodePackedProtoField(schema, ProtoFieldDef{Type: "float", Repeated: true}, f32Raw)
	if !ok || len(f32Vals) != 4 {
		t.Fatalf("unexpected float packed decode: ok=%v vals=%v", ok, f32Vals)
	}
	if f32Vals[1] != "NaN" || f32Vals[2] != "+Inf" || f32Vals[3] != "-Inf" {
		t.Fatalf("expected stringified float NaN/+Inf/-Inf, got %#v", f32Vals)
	}
	if _, err := json.Marshal(f32Vals); err != nil {
		t.Fatalf("json.Marshal float packed vals failed: %v", err)
	}

	var f64Raw []byte
	for _, v := range []float64{2.25, math.NaN(), math.Inf(1), math.Inf(-1)} {
		var b [8]byte
		binary.LittleEndian.PutUint64(b[:], math.Float64bits(v))
		f64Raw = append(f64Raw, b[:]...)
	}
	f64Vals, ok := decodePackedProtoField(schema, ProtoFieldDef{Type: "double", Repeated: true}, f64Raw)
	if !ok || len(f64Vals) != 4 {
		t.Fatalf("unexpected double packed decode: ok=%v vals=%v", ok, f64Vals)
	}
	if f64Vals[1] != "NaN" || f64Vals[2] != "+Inf" || f64Vals[3] != "-Inf" {
		t.Fatalf("expected stringified double NaN/+Inf/-Inf, got %#v", f64Vals)
	}
	if _, err := json.Marshal(f64Vals); err != nil {
		t.Fatalf("json.Marshal double packed vals failed: %v", err)
	}
}
