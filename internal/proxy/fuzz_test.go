package proxy

import (
	"bytes"
	"strings"
	"testing"
)

func FuzzProxyRouter(f *testing.F) {
	seeds := []struct {
		host string
		path string
	}{
		{"app.test", "/"},
		{"APP.TEST:8080", "/assets/app.css"},
		{"[::1]:443", "/index.html"},
		{"127.0.0.1:8000", "/api/v1/users"},
		{"app.test.", "/foo/../bar"},
		{"app.test\r\nEvil: 1", "/"},
		{"app..test", "/../../etc/passwd"},
		{"user@app.test", "/..\\windows\\system32"},
		{"", ""},
		{"-bad.test", "/null\x00byte.txt"},
		{strings.Repeat("a", 300) + ".test", "/" + strings.Repeat("x/", 50)},
	}
	for _, s := range seeds {
		f.Add(s.host, s.path)
	}

	docRoot := f.TempDir()
	rt, err := NewRouteTable(Route{Domain: "app.test", DocRoot: docRoot, Runtime: "static"})
	if err != nil {
		f.Fatalf("NewRouteTable: %v", err)
	}

	f.Fuzz(func(t *testing.T, host, reqPath string) {
		norm, err := NormalizeHost(host)
		if err == nil {
			if strings.ContainsAny(norm, "\r\n/\\?#@%,; ") {
				t.Fatalf("NormalizeHost returned forbidden byte in %q (input %q)", norm, host)
			}
			_, _ = rt.Lookup(host)
		}
		_, _ = ResolveStaticPath(docRoot, reqPath)
	})
}

func FuzzFastCGIRecord(f *testing.F) {
	var valid bytes.Buffer
	_ = EncodeFCGIRecord(&valid, FCGIRecord{
		Type:      fcgiStdout,
		RequestID: 1,
		Content:   []byte("Content-Type: text/plain\r\n\r\nhi"),
	})
	var endRec bytes.Buffer
	_ = EncodeFCGIRecord(&endRec, FCGIRecord{
		Type:      fcgiEndRequest,
		RequestID: 1,
		Content:   make([]byte, 8),
	})

	f.Add(valid.Bytes())
	f.Add(endRec.Bytes())
	f.Add([]byte{1, 6, 0, 1, 0, 0, 0, 0})
	f.Add([]byte{1, 6, 0, 1, 0, 5, 3, 0, 'h', 'e', 'l', 'l', 'o', 0, 0, 0})
	f.Add([]byte{2, 6, 0, 1, 0, 0, 0, 0}) // invalid version
	f.Add([]byte{1, 99, 0, 1, 0, 0, 0, 0})
	f.Add([]byte{1, 6, 0, 1, 0xff, 0xff, 0, 0}) // max length truncated
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, data []byte) {
		rec, err := DecodeFCGIRecord(bytes.NewReader(data))
		if err != nil {
			return
		}
		if len(rec.Content) > fcgiMaxContentLen {
			t.Fatalf("decoded record content length %d exceeds %d", len(rec.Content), fcgiMaxContentLen)
		}
		var out bytes.Buffer
		if err := EncodeFCGIRecord(&out, rec); err != nil {
			t.Fatalf("re-encoding valid decoded record failed: %v", err)
		}
		roundTrip, err := DecodeFCGIRecord(&out)
		if err != nil {
			t.Fatalf("decoding re-encoded record failed: %v", err)
		}
		if roundTrip.Type != rec.Type || roundTrip.RequestID != rec.RequestID || !bytes.Equal(roundTrip.Content, rec.Content) {
			t.Fatalf("round-trip mismatch")
		}
	})
}
