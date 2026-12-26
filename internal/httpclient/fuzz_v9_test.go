package httpclient

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"testing"
	"time"
)

func FuzzGRPCProtoWire(f *testing.F) {
	f.Add([]byte{}, "base64", "")
	f.Add(encodeProtoBytesField(1, []byte("hello")), "base64", base64.StdEncoding.EncodeToString(encodeProtoBytesField(1, []byte("hello"))))
	f.Add(encodeProtoVarintField(2, 42), "hex", hex.EncodeToString(encodeProtoVarintField(2, 42)))
	f.Add(encodeProtoFixed64Field(3, 0x3ff0000000000000), "json", `{"1":"hi","2":7,"3":1.5,"4":{"1":true}}`)
	var f32 [5]byte
	f32[0] = (4 << 3) | 5
	binary.LittleEndian.PutUint32(f32[1:], 0x3f800000)
	f.Add(f32[:], "json", `{"0":"invalid"}`)
	f.Add([]byte{0x0a, 0xff, 0xff}, "hex", "zzzz")
	f.Add([]byte{0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x02}, "unknown", "{")

	f.Fuzz(func(t *testing.T, wire []byte, format, payload string) {
		if len(wire) > 16<<10 || len(payload) > 16<<10 {
			return
		}
		fields, err := DecodeProtoWireFields(wire, 0)
		if err == nil {
			for _, field := range fields {
				_ = decodeSubMessage(field)
			}
		}
		if encoded, eerr := encodeGRPCPayload(format, payload); eerr == nil && len(encoded) > 0 {
			_, _ = DecodeProtoWireFields(encoded, 0)
		}
	})
}

func FuzzParseSetCookieHeaders(f *testing.F) {
	f.Add("https://app.test/api/v1/login", "session=abc123; Path=/; HttpOnly; Secure; SameSite=Lax")
	f.Add("http://127.0.0.1:8080/home", "theme=dark; Domain=127.0.0.1; Max-Age=3600")
	f.Add("https://sub.example.test/a/b/c", "csrf=tok; Domain=.example.test; Path=/a; SameSite=Strict")
	f.Add("https://app.test/", "expired=1; Max-Age=-1")
	f.Add("https://app.test/", "bad=1; Domain=test")
	f.Add("://bad-url", "a=b\r\nInjected: true; Path=/")
	f.Add("", "")

	f.Fuzz(func(_ *testing.T, rawURL, line string) {
		if len(rawURL) > 4<<10 || len(line) > 8<<10 {
			return
		}
		items := ParseSetCookieHeaders(rawURL, []string{line})
		for _, item := range items {
			_ = IsSensitiveCookie(item.Name, item.HttpOnly)
		}
		_ = FormatCookieHeader(items)
		_ = MatchCookiesForURL(rawURL, items, time.Time{})
	})
}

func FuzzParseGraphQLWSFrame(f *testing.F) {
	f.Add([]byte(`{"type":"connection_ack"}`))
	f.Add([]byte(`{"id":"sub-1","type":"next","payload":{"data":{"ping":"pong"}}}`))
	f.Add([]byte(`{"id":"sub-1","type":"error","payload":[{"message":"boom"}]}`))
	f.Add([]byte(`{"id":"sub-1","type":"complete"}`))
	f.Add([]byte(`{"type":"ping","payload":{"ts":123}}`))
	f.Add([]byte(`{"type":"pong"}`))
	f.Add([]byte(`{"type":"custom","id":"  x  ","payload":null}`))
	f.Add([]byte(`{`))
	f.Add([]byte(``))

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 32<<10 {
			return
		}
		msgType, id, frame, err := ParseGraphQLWSFrame(raw)
		if err != nil {
			return
		}
		if frame.Event != msgType {
			t.Fatalf("frame.Event=%q != msgType=%q", frame.Event, msgType)
		}
		if frame.ID != id {
			t.Fatalf("frame.ID=%q != id=%q", frame.ID, id)
		}
		if msgType != "" {
			_, _ = FormatGraphQLWSMessage(msgType, id, map[string]string{"k": "v"})
		}
	})
}
