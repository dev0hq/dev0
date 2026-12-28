package httpclient

import (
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
