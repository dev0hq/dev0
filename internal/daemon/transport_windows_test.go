//go:build windows

package daemon

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestPipeTransportCancelOverlappedAwait(t *testing.T) {
	ep := testEndpoint(t, "cancel-ov")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	defer func() { _ = ln.Close() }()

	accepted := make(chan net.Conn, 1)
	go func() {
		c, aErr := ln.Accept()
		if aErr == nil {
			accepted <- c
		}
	}()

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer dialCancel()
	client, err := Dial(dialCtx, ep)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer func() { _ = client.Close() }()

	var server net.Conn
	select {
	case server = <-accepted:
		defer func() { _ = server.Close() }()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Accept")
	}

	// Stress repeated deadline timeouts on pending ReadFile calls so cancelOverlapped
	// runs CancelIoEx + GetOverlappedResult(wait=true) before returning stack-allocated OVERLAPPED.
	buf := make([]byte, 64)
	for i := 0; i < 20; i++ {
		if err := server.SetReadDeadline(time.Now().Add(5 * time.Millisecond)); err != nil {
			t.Fatalf("SetReadDeadline: %v", err)
		}
		_, rErr := server.Read(buf)
		var ne net.Error
		if !errors.As(rErr, &ne) || !ne.Timeout() {
			t.Fatalf("iter %d: expected timeout error, got %v", i, rErr)
		}
	}

	// Cancel an already-expired deadline before WaitForMultipleObjects.
	_ = server.SetReadDeadline(time.Now().Add(-time.Second))
	if _, rErr := server.Read(buf); rErr == nil {
		t.Fatal("expected timeout on expired deadline")
	}

	// Verify connection remains healthy after cancellations.
	_ = server.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatalf("Write after cancel: %v", err)
	}
	n, err := server.Read(buf)
	if err != nil || string(buf[:n]) != "ping" {
		t.Fatalf("Read after cancel: n=%d data=%q err=%v", n, string(buf[:n]), err)
	}

	// Close listener while waitConnect is blocked on pending ConnectNamedPipe.
	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		_ = ln.Close()
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out closing listener with pending waitConnect")
	}
}
