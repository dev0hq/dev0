package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// blockingChunkReader yields two chunks separated by a gate channel so tests can prove
// the first FCGI_STDIN chunk is transmitted to the responder before the full body is read.
type blockingChunkReader struct {
	chunks [][]byte
	idx    int
	gate   <-chan struct{}
}

func (r *blockingChunkReader) Read(p []byte) (int, error) {
	if r.idx >= len(r.chunks) {
		return 0, io.EOF
	}
	if r.idx == 1 && r.gate != nil {
		<-r.gate
	}
	n := copy(p, r.chunks[r.idx])
	r.chunks[r.idx] = r.chunks[r.idx][n:]
	if len(r.chunks[r.idx]) == 0 {
		r.idx++
	}
	return n, nil
}

func TestFastCGIStreamingStdinAndBodyCap(t *testing.T) {
	docRoot := t.TempDir()
	scriptPath := filepath.Join(docRoot, "upload.php")
	writeTestFile(t, scriptPath, []byte("<?php echo 'ok';"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	gate := make(chan struct{})
	firstChunkSeen := make(chan int, 1)
	receivedTotal := make(chan int, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		var total int
		var reqID uint16
		sentGate := false
		for {
			rec, err := DecodeFCGIRecord(conn)
			if err != nil {
				return
			}
			reqID = rec.RequestID
			if rec.Type != fcgiStdin {
				continue
			}
			if len(rec.Content) == 0 {
				receivedTotal <- total
				_ = EncodeFCGIRecord(conn, FCGIRecord{
					Type:      fcgiStdout,
					RequestID: reqID,
					Content:   []byte(fmt.Sprintf("Content-Type: text/plain\r\n\r\nbytes=%d", total)),
				})
				end := make([]byte, 8)
				end[4] = fcgiRequestComplete
				_ = EncodeFCGIRecord(conn, FCGIRecord{Type: fcgiEndRequest, RequestID: reqID, Content: end})
				return
			}
			total += len(rec.Content)
			if !sentGate {
				sentGate = true
				firstChunkSeen <- len(rec.Content)
				close(gate)
			}
		}
	}()

	chunk1 := bytes.Repeat([]byte("a"), 40*1024)
	chunk2 := bytes.Repeat([]byte("b"), 40*1024)
	reader := &blockingChunkReader{
		chunks: [][]byte{chunk1, chunk2},
		gate:   gate,
	}

	req := httptest.NewRequest(http.MethodPost, "http://php.test/upload.php", io.NopCloser(reader))
	req.ContentLength = -1 // unknown-length streaming request
	rec := httptest.NewRecorder()

	client := &FCGIClient{Timeout: 5 * time.Second, MaxBodyBytes: 128 * 1024}
	_, _, err = client.ServeHTTP(rec, req, ln.Addr().String(), docRoot, scriptPath, "/upload.php", "")
	if err != nil {
		t.Fatalf("ServeHTTP streaming: %v", err)
	}

	select {
	case firstLen := <-firstChunkSeen:
		if firstLen <= 0 || firstLen > fcgiStdinChunkLen {
			t.Fatalf("unexpected first streamed chunk size: %d", firstLen)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first FCGI_STDIN chunk was not streamed before body EOF")
	}

	gotTotal := <-receivedTotal
	if gotTotal != 80*1024 {
		t.Fatalf("streamed total = %d, want %d", gotTotal, 80*1024)
	}
	if rec.Body.String() != fmt.Sprintf("bytes=%d", 80*1024) {
		t.Fatalf("unexpected response body: %q", rec.Body.String())
	}

	// Verify MaxBodyBytes cap rejects both known-length and unknown-length streams.
	smallClient := &FCGIClient{Timeout: 2 * time.Second, MaxBodyBytes: 1024}
	bigKnown := httptest.NewRequest(http.MethodPost, "http://php.test/upload.php", bytes.NewReader(bytes.Repeat([]byte("x"), 2048)))
	_, _, err = smallClient.ServeHTTP(httptest.NewRecorder(), bigKnown, ln.Addr().String(), docRoot, scriptPath, "/upload.php", "")
	if err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("expected body cap error for known length, got %v", err)
	}

	// Unknown-length streaming overflow must also fail closed with 413 via Server.
	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen2: %v", err)
	}
	defer func() { _ = ln2.Close() }()
	go func() {
		conn, err := ln2.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.Copy(io.Discard, conn)
	}()
	_, portStr, _ := net.SplitHostPort(ln2.Addr().String())
	var port2 int
	_, _ = fmt.Sscanf(portStr, "%d", &port2)
	srv, err := NewServer(ServerConfig{
		HTTPAddr: "127.0.0.1:0",
		Routes:   []Route{{Domain: "php.test", DocRoot: docRoot, Runtime: "php", PHPPort: port2}},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	srv.fcgi.MaxBodyBytes = 1024
	bigStream := httptest.NewRequest(http.MethodPost, "http://php.test/upload.php", io.NopCloser(bytes.NewReader(bytes.Repeat([]byte("z"), 4096))))
	bigStream.ContentLength = -1
	rec413 := httptest.NewRecorder()
	srv.ServeHTTP(rec413, bigStream)
	if rec413.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("stream overflow status = %d, want 413", rec413.Code)
	}
}

func TestFastCGIKeepConnPoolReuseCapAndShutdown(t *testing.T) {
	docRoot := t.TempDir()
	scriptPath := filepath.Join(docRoot, "index.php")
	writeTestFile(t, scriptPath, []byte("<?php echo 'ok';"))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	var acceptCount atomic.Int32
	var reqCount atomic.Int32
	var forceCloseNext atomic.Bool
	var eofWithoutEndNext atomic.Bool

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			acceptCount.Add(1)
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				for {
					var reqID uint16
					keep := false
					for {
						rec, err := DecodeFCGIRecord(c)
						if err != nil {
							return
						}
						reqID = rec.RequestID
						if rec.Type == fcgiBeginRequest && len(rec.Content) >= 3 {
							keep = rec.Content[2]&fcgiKeepConn != 0
						}
						if rec.Type == fcgiStdin && len(rec.Content) == 0 {
							break
						}
					}
					n := reqCount.Add(1)
					_ = EncodeFCGIRecord(c, FCGIRecord{
						Type:      fcgiStdout,
						RequestID: reqID,
						Content:   []byte(fmt.Sprintf("Content-Type: text/plain\r\n\r\nreq-%d", n)),
					})
					if eofWithoutEndNext.Swap(false) {
						return
					}
					end := make([]byte, 8)
					end[4] = fcgiRequestComplete
					_ = EncodeFCGIRecord(c, FCGIRecord{Type: fcgiEndRequest, RequestID: reqID, Content: end})
					if !keep || forceCloseNext.Swap(false) {
						return
					}
				}
			}(conn)
		}
	}()

	addr := ln.Addr().String()
	client := &FCGIClient{
		Timeout:      5 * time.Second,
		KeepAlive:    true,
		MaxIdleConns: 2,
		IdleTimeout:  30 * time.Second,
	}
	defer func() { _ = client.Close() }()

	// 1. Sequential requests must reuse a single pooled TCP connection.
	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil)
		rec := httptest.NewRecorder()
		if _, _, err := client.ServeHTTP(rec, req, addr, docRoot, scriptPath, "/index.php", ""); err != nil {
			t.Fatalf("sequential request %d: %v", i, err)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("sequential request %d status=%d", i, rec.Code)
		}
	}
	if got := acceptCount.Load(); got != 1 {
		t.Fatalf("expected 1 accepted connection across 5 sequential keep-alive requests, got %d", got)
	}
	if idle := client.IdleCount(addr); idle != 1 {
		t.Fatalf("IdleCount = %d, want 1", idle)
	}

	// 2. Concurrent fan-out must respect MaxIdleConns=2 cap.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil)
			rec := httptest.NewRecorder()
			if _, _, err := client.ServeHTTP(rec, req, addr, docRoot, scriptPath, "/index.php", ""); err != nil {
				t.Errorf("concurrent request: %v", err)
			}
		}()
	}
	wg.Wait()
	if idle := client.IdleCount(addr); idle > 2 {
		t.Fatalf("IdleCount = %d exceeded MaxIdleConns=2", idle)
	}

	// 3. EOF without FCGI_END_REQUEST must NOT return the dead socket to the pool.
	client.CloseIdleConnections()
	eofWithoutEndNext.Store(true)
	recEOF := httptest.NewRecorder()
	if _, _, err := client.ServeHTTP(recEOF, httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil), addr, docRoot, scriptPath, "/index.php", ""); err != nil {
		t.Fatalf("eof-after-stdout request: %v", err)
	}
	if idle := client.IdleCount(addr); idle != 0 {
		t.Fatalf("expected dead EOF connection not pooled, IdleCount=%d", idle)
	}

	// 4. Stale pooled connection closed by server recovers via single transparent retry.
	forceCloseNext.Store(true)
	if _, _, err := client.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil), addr, docRoot, scriptPath, "/index.php", ""); err != nil {
		t.Fatalf("prime stale conn: %v", err)
	}
	// Give remote goroutine a moment to close TCP side while conn sits in idle pool.
	time.Sleep(30 * time.Millisecond)
	recRetry := httptest.NewRecorder()
	if _, _, err := client.ServeHTTP(recRetry, httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil), addr, docRoot, scriptPath, "/index.php", ""); err != nil {
		t.Fatalf("stale idle conn retry failed: %v", err)
	}
	if recRetry.Code != http.StatusOK {
		t.Fatalf("stale retry status=%d, want 200", recRetry.Code)
	}

	// 5. Close shuts down pool cleanly and prevents further pooling.
	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if idle := client.IdleCount(""); idle != 0 {
		t.Fatalf("IdleCount after Close = %d, want 0", idle)
	}
	// Calling ServeHTTP after Close still works via direct dial without leaking into idle pool.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	reqAfter := httptest.NewRequest(http.MethodGet, "http://php.test/index.php", nil).WithContext(ctx)
	if _, _, err := client.ServeHTTP(httptest.NewRecorder(), reqAfter, addr, docRoot, scriptPath, "/index.php", ""); err != nil {
		t.Fatalf("ServeHTTP after Close: %v", err)
	}
	if idle := client.IdleCount(""); idle != 0 {
		t.Fatalf("IdleCount after Close + request = %d, want 0", idle)
	}
}

func TestFCGIKeepAliveDeadSocketProbe(t *testing.T) {
	c1, c2 := net.Pipe()
	defer func() { _ = c1.Close() }()
	// Live idle connection should probe alive (timeout on read deadline).
	if !isIdleFCGIConnAlive(c1) {
		t.Fatal("expected live idle conn to probe alive")
	}
	// Closing peer should probe dead immediately.
	_ = c2.Close()
	if isIdleFCGIConnAlive(c1) {
		t.Fatal("expected closed peer conn to probe dead")
	}
	// Unsolicited bytes on an idle FastCGI socket must be rejected.
	d1, d2 := net.Pipe()
	defer func() { _ = d1.Close(); _ = d2.Close() }()
	go func() { _, _ = d2.Write([]byte("X")) }()
	if isIdleFCGIConnAlive(d1) {
		t.Fatal("expected dirty idle conn with unsolicited bytes to probe dead")
	}
}
