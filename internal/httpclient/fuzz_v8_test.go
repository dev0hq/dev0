package httpclient

import (
	"strings"
	"testing"
)

func FuzzParseHAR(f *testing.F) {
	seeds := []string{
		`{"log":{"version":"1.2","entries":[{"request":{"method":"GET","url":"https://api.example.com/users?token=abc","headers":[{"name":"Authorization","value":"Bearer secret"}]}}]}}`,
		`{"log":{"version":"1.2","entries":[{"request":{"method":"POST","url":"http://127.0.0.1:8080/items","headers":[{"name":"Content-Type","value":"application/json"}],"postData":{"mimeType":"application/json","text":"{\"a\":1}"}}}]}}`,
		`{"log":{"version":"1.2","entries":[]}}`,
		`{"log":{"version":"1.1","entries":null}}`,
		`{"log":{}}`,
		`[]`,
		`{`,
		``,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	redact := func(s string) string {
		return strings.ReplaceAll(s, "secret", "[REDACTED]")
	}
	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > 64<<10 {
			return
		}
		_ = LooksLikeHAR(raw)
		col, err := ParseHAR(raw, redact)
		if err != nil {
			return
		}
		if len(col.Requests) > maxImportedReqs {
			t.Fatalf("ParseHAR exceeded maxImportedReqs: %d > %d", len(col.Requests), maxImportedReqs)
		}
	})
}
