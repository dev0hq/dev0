//go:build !windows

package proxy

import (
	"encoding/binary"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFCGIUnixSocketRoundTrip(t *testing.T) {
	dir := t.TempDir()
	docRoot := filepath.Join(dir, "public")
	if err := os.MkdirAll(docRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(docRoot, "index.php")
	if err := os.WriteFile(scriptPath, []byte("<?php echo 'ok';"), 0o644); err != nil {
		t.Fatal(err)
	}
	sockPath := filepath.Join(dir, "php-fpm.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer func() { _ = ln.Close() }()

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, aErr := ln.Accept()
		if aErr != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			rec, dErr := DecodeFCGIRecord(conn)
			if dErr != nil {
				return
			}
			if rec.Type == fcgiStdin && len(rec.Content) == 0 {
				break
			}
		}
		_ = writeFCGIStream(conn, fcgiStdout, 1, []byte("Status: 200 OK\r\nContent-Type: text/plain\r\n\r\nunix-fcgi-ok"))
		var end [8]byte
		binary.BigEndian.PutUint32(end[0:4], 0)
		end[4] = fcgiRequestComplete
		_ = EncodeFCGIRecord(conn, FCGIRecord{Type: fcgiEndRequest, RequestID: 1, Content: end[:]})
	}()

	client := &FCGIClient{}
	req := httptest.NewRequest(http.MethodGet, "http://unix.test/index.php", nil)
	rec := httptest.NewRecorder()
	_, _, err = client.ServeHTTP(rec, req, "unix://"+sockPath, docRoot, scriptPath, "/index.php", "")
	<-done
	if err != nil {
		t.Fatalf("FCGIClient unix round-trip error: %v", err)
	}
	if rec.Code != http.StatusOK || rec.Body.String() != "unix-fcgi-ok" {
		t.Fatalf("got status=%d body=%q, want 200 unix-fcgi-ok", rec.Code, rec.Body.String())
	}
}
