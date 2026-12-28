package mailpit

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSMTPFallbackRejectsNonLoopback(t *testing.T) {
	srv := NewSMTPFallbackServer()
	if _, err := srv.Start("0.0.0.0", 0); err == nil {
		t.Fatal("expected 0.0.0.0 bind to be rejected")
	}
	if _, err := srv.Start("8.8.8.8", 0); err == nil {
		t.Fatal("expected public IP bind to be rejected")
	}
}

func TestSMTPFallbackCaptureDiagnosticsAndLoopbackLinks(t *testing.T) {
	srv := NewSMTPFallbackServer()
	st, err := srv.Start("127.0.0.1", 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() { _ = srv.Stop() }()

	localWeb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer localWeb.Close()

	conn, err := net.Dial("tcp", st.Addr)
	if err != nil {
		t.Fatalf("dial SMTP: %v", err)
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	send := func(cmd string) {
		if _, err := fmt.Fprintf(conn, "%s\r\n", cmd); err != nil {
			t.Fatal(err)
		}
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if len(line) >= 4 && line[3] == ' ' {
				break
			}
		}
	}
	send("EHLO dev0.test")
	send("MAIL FROM:<app@dev0.test>")
	send("RCPT TO:<user@dev0.test>")
	send("DATA")
	raw := strings.Join([]string{
		"From: App <app@dev0.test>",
		"To: user@dev0.test",
		"Subject: Verify OTP 482910",
		"Message-ID: <1@dev0.test>",
		"Date: Mon, 26 Dec 2026 12:00:00 +0000",
		"Content-Type: text/plain; charset=utf-8",
		"Received-SPF: pass",
		"DKIM-Signature: v=1; a=rsa-sha256; d=dev0.test; s=sel; b=abc123",
		"",
		"Click " + localWeb.URL + "/verify or https://example.com/skip",
		".",
	}, "\r\n") + "\r\n"
	if _, err := conn.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	send("QUIT")

	page := srv.SearchMessages("Verify", 0, 10)
	if page.Total != 1 || page.Unread != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}
	id := page.Messages[0].ID
	hdrs, err := srv.GetHeaders(id)
	if err != nil {
		t.Fatal(err)
	}
	diag := DiagnoseHeaders(id, hdrs)
	if !diag.MIMEValid || diag.SPFStatus != "present" || diag.DKIMStatus != "present" {
		t.Fatalf("unexpected diagnostics: %+v", diag)
	}
	detail, err := srv.GetMessage(id)
	if err != nil {
		t.Fatal(err)
	}
	checks := CheckLoopbackLinks(context.Background(), detail.Text, detail.HTML)
	if len(checks) != 2 || !checks[0].Loopback || !checks[0].OK || checks[1].Loopback {
		t.Fatalf("unexpected loopback link checks: %+v", checks)
	}
}

func TestSMTPFallbackRejectsOversizedCommandLineAndClosesActiveConn(t *testing.T) {
	srv := NewSMTPFallbackServer()
	st, err := srv.Start("127.0.0.1", 0)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	conn, err := net.Dial("tcp", st.Addr)
	if err != nil {
		t.Fatalf("dial SMTP: %v", err)
	}
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	_, _ = fmt.Fprintf(conn, "EHLO %s\r\n", strings.Repeat("a", maxSMTPCmdLineBytes+128))
	resp, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("expected 500 response for oversized line, got err: %v", err)
	}
	if !strings.HasPrefix(resp, "500 ") {
		t.Fatalf("expected 500 Line too long, got %q", resp)
	}
	// Open idle client conn and ensure Stop() returns promptly by closing active conns.
	idle, err := net.Dial("tcp", st.Addr)
	if err != nil {
		t.Fatalf("dial idle SMTP: %v", err)
	}
	defer func() { _ = idle.Close() }()
	if err := srv.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
