package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/mailpit"
)

func TestDaemonMailFallbackWiringPersistenceAndLoopbackGuard(t *testing.T) {
	ep := testSocketEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("daemon.Listen(%s): %v", ep, err)
	}
	defer func() { _ = ln.Close() }()

	srv := daemon.NewServer(daemon.ServerConfig{Version: "test", Endpoint: ep})
	wiring := newDaemonMailWiring(nil, nil)
	if err := wiring.Register(srv); err != nil {
		t.Fatalf("wiring.Register: %v", err)
	}
	defer func() { _ = wiring.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	// Client 1 starts the fallback server on an ephemeral loopback port.
	c1 := daemon.NewClient(ep, time.Second)
	var badSt mailpit.SMTPFallbackStatus
	if err := c1.Call(ctx, "mail.fallback.start", map[string]any{"host": "8.8.8.8", "port": 0}, &badSt); err == nil {
		t.Fatal("expected non-loopback host to be rejected")
	}
	var unkSt mailpit.SMTPFallbackStatus
	if err := c1.Call(ctx, "mail.fallback.start", map[string]any{"bogus": true}, &unkSt); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}

	var started mailpit.SMTPFallbackStatus
	if err := c1.Call(ctx, "mail.fallback.start", map[string]any{"port": 0}, &started); err != nil {
		t.Fatalf("mail.fallback.start: %v", err)
	}
	if !started.Running || started.Port <= 0 {
		t.Fatalf("expected running ephemeral SMTP fallback, got %+v", started)
	}

	// Send a real email over SMTP into the daemon-owned listener.
	conn, err := net.DialTimeout("tcp", started.Addr, 2*time.Second)
	if err != nil {
		t.Fatalf("dial SMTP %s: %v", started.Addr, err)
	}
	r := bufio.NewReader(conn)
	_, _ = r.ReadString('\n')
	send := func(cmd string) {
		_, _ = fmt.Fprintf(conn, "%s\r\n", cmd)
		for {
			line, rerr := r.ReadString('\n')
			if rerr != nil || (len(line) >= 4 && line[3] == ' ') {
				return
			}
		}
	}
	send("EHLO dev0.test")
	send("MAIL FROM:<app@dev0.test>")
	send("RCPT TO:<user@dev0.test>")
	send("DATA")
	_, _ = conn.Write([]byte("From: app@dev0.test\r\nTo: user@dev0.test\r\nSubject: Persist Check\r\n\r\nhello daemon\r\n.\r\n"))
	_, _ = r.ReadString('\n')
	send("QUIT")
	_ = conn.Close()

	// Client 2 (simulating a fresh CLI invocation after Client 1 exits) still sees the running server & message.
	c2 := daemon.NewClient(ep, time.Second)
	var st mailpit.SMTPFallbackStatus
	if err := c2.Call(ctx, "mail.fallback.status", nil, &st); err != nil {
		t.Fatalf("mail.fallback.status: %v", err)
	}
	if !st.Running || st.MessageCount != 1 || st.UnreadCount != 1 {
		t.Fatalf("expected persistent running server with 1 unread message, got %+v", st)
	}
	var page mailpit.MessagePage
	if err := c2.Call(ctx, "mail.fallback.search", map[string]any{"query": "Persist", "limit": 10}, &page); err != nil {
		t.Fatalf("mail.fallback.search: %v", err)
	}
	if page.Total != 1 || len(page.Messages) != 1 {
		t.Fatalf("unexpected search page: %+v", page)
	}
	id := page.Messages[0].ID

	var detail mailpit.MessageDetail
	if err := c2.Call(ctx, "mail.fallback.get", map[string]string{"id": id}, &detail); err != nil {
		t.Fatalf("mail.fallback.get: %v", err)
	}
	if !strings.Contains(detail.Text, "hello daemon") {
		t.Fatalf("unexpected message detail: %+v", detail)
	}

	var hdrs map[string][]string
	if err := c2.Call(ctx, "mail.fallback.headers", map[string]string{"id": id}, &hdrs); err != nil {
		t.Fatalf("mail.fallback.headers: %v", err)
	}
	if len(hdrs["Subject"]) == 0 {
		t.Fatalf("expected Subject header, got %+v", hdrs)
	}

	if err := c2.Call(ctx, "mail.fallback.mark_read", map[string]any{"id": id, "read": true}, nil); err != nil {
		t.Fatalf("mail.fallback.mark_read: %v", err)
	}
	if err := c2.Call(ctx, "mail.fallback.status", nil, &st); err != nil {
		t.Fatalf("mail.fallback.status after mark_read: %v", err)
	}
	if st.UnreadCount != 0 {
		t.Fatalf("expected 0 unread after mark_read, got %+v", st)
	}

	if err := c2.Call(ctx, "mail.fallback.delete", map[string]string{"id": id}, nil); err != nil {
		t.Fatalf("mail.fallback.delete: %v", err)
	}
	if err := c2.Call(ctx, "mail.fallback.clear", nil, nil); err != nil {
		t.Fatalf("mail.fallback.clear: %v", err)
	}
	if err := c2.Call(ctx, "mail.fallback.stop", nil, nil); err != nil {
		t.Fatalf("mail.fallback.stop: %v", err)
	}
	if err := c2.Call(ctx, "mail.fallback.status", nil, &st); err != nil {
		t.Fatalf("mail.fallback.status after stop: %v", err)
	}
	if st.Running {
		t.Fatalf("expected stopped SMTP fallback, got %+v", st)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatalf("srv.Serve: %v", err)
	}
}
