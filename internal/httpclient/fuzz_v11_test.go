package httpclient

import (
	"testing"
)

func FuzzGRPCWireCodec(f *testing.F) {
	f.Add("json", `{"1":"hello","2":42,"3":true,"4":{"1":"nested"}}`, uint64(1), uint64(42), "dev0")
	f.Add("base64", "CgVoZWxsbxAq", uint64(2), uint64(0), "")
	f.Add("hex", "0a0568656c6c6f102a", uint64(3), uint64(123456789), "a\nb")
	f.Add("json", `{"0":"invalid-field-zero"}`, uint64(4), uint64(7), "\x00\x01")
	f.Add("xml", "deadbeef", uint64(5), uint64(1), "x")
	f.Add("json", `{"1":{"1":{"1":{"1":{"1":{"1":{"1":{"1":{"1":{"1":"deep"}}}}}}}}}}`, uint64(10), uint64(99), "deep")

	f.Fuzz(func(t *testing.T, format, payload string, fnum, num uint64, text string) {
		if len(format) > 32 || len(payload) > 8192 || len(text) > 512 {
			return
		}
		_ = isPrintableUTF8([]byte(text))

		if raw, err := encodeGRPCPayload(format, payload); err == nil {
			if fields, dErr := DecodeProtoWireFields(raw, 0); dErr == nil {
				for _, field := range fields {
					if field.WireType == "bytes" {
						_ = decodeSubMessage(field)
					}
				}
			}
		}

		// Round-trip synthetic encoded fields using valid non-zero field numbers.
		fn := (fnum % 1000) + 1
		var synth []byte
		synth = append(synth, encodeProtoVarintField(fn, num)...)
		synth = append(synth, encodeProtoFixed64Field(fn+1, num)...)
		synth = append(synth, encodeProtoBytesField(fn+2, []byte(text))...)
		fields, err := DecodeProtoWireFields(synth, 0)
		if err != nil {
			t.Fatalf("DecodeProtoWireFields failed on synthetic valid wire bytes: %v", err)
		}
		if len(fields) != 3 {
			t.Fatalf("DecodeProtoWireFields decoded %d fields, want 3", len(fields))
		}
	})
}
