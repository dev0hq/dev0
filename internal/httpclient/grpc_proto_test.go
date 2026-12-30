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

func TestProtoMapAndOneofRoundTripAndConflict(t *testing.T) {
	proto := `
syntax = "proto3";
package acme.v2;
message Meta {
  string label = 1;
}
message Envelope {
  map<string, int32> counts = 1;
  map<int32, Meta> by_id = 2;
  oneof choice {
    string text = 3;
    int32 code = 4;
  }
}
`
	schema, err := ParseProtoSchema(proto)
	if err != nil {
		t.Fatalf("ParseProtoSchema: %v", err)
	}
	raw, err := EncodeProtoJSONWithSchema(schema, "Envelope", `{
		"counts": {"alpha": 2, "beta": -1},
		"by_id": {"0": {"label": "zero"}, "7": {"label": "seven"}},
		"text": "hello"
	}`)
	if err != nil {
		t.Fatalf("EncodeProtoJSONWithSchema: %v", err)
	}
	dec, err := DecodeProtoWireWithSchema(schema, "Envelope", raw)
	if err != nil {
		t.Fatalf("DecodeProtoWireWithSchema: %v", err)
	}
	counts, ok := dec["counts"].(map[string]any)
	if !ok || counts["alpha"] != int64(2) || counts["beta"] != int64(-1) {
		t.Fatalf("unexpected counts map: %#v", dec["counts"])
	}
	byID, ok := dec["by_id"].(map[string]any)
	if !ok {
		t.Fatalf("unexpected by_id map: %#v", dec["by_id"])
	}
	zeroMeta, ok := byID["0"].(map[string]any)
	if !ok || zeroMeta["label"] != "zero" {
		t.Fatalf("expected default-zero map key 0 decoded, got %#v", byID)
	}
	if dec["text"] != "hello" {
		t.Fatalf("expected oneof text='hello', got %#v", dec["text"])
	}

	// Setting both branches of oneof must fail loudly.
	if _, err := EncodeProtoJSONWithSchema(schema, "Envelope", `{"text":"a","code":1}`); err == nil {
		t.Fatal("expected oneof conflict error when both text and code are set")
	}

	// Summary exposes oneof and map metadata for UI auto-fill.
	summary := schema.Summary()
	foundOneof := false
	foundMap := false
	for _, m := range summary.Messages {
		if m.Name != "acme.v2.Envelope" {
			continue
		}
		for _, f := range m.Fields {
			if f.Name == "text" && f.Oneof == "choice" {
				foundOneof = true
			}
			if f.Name == "counts" && f.MapKey == "string" && f.MapValue == "int32" {
				foundMap = true
			}
		}
	}
	if !foundOneof || !foundMap {
		t.Fatalf("expected oneof & map metadata in summary: foundOneof=%v foundMap=%v summary=%+v", foundOneof, foundMap, summary)
	}
}
