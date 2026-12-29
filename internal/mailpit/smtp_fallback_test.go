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

func TestSMTPFallbackAttachmentBytesDeleteBySearchAndOnChange(t *testing.T) {
	srv := NewSMTPFallbackServer()
	changes := 0
	off := srv.SetOnChange(func() { changes++ })
	defer off()

	raw := strings.Join([]string{
		"From: sender@dev0.test",
		"To: dev@dev0.test",
		"Subject: Invoice #42",
		"MIME-Version: 1.0",
		`Content-Type: multipart/mixed; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"See attached invoice.",
		"--b1",
		"Content-Type: text/plain; name=\"inv.txt\"",
		"Content-Disposition: attachment; filename=\"inv.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		"aGVsbG8gd29ybGQ=",
		"--b1--",
	}, "\r\n")
	srv.storeMessage("sender@dev0.test", []string{"dev@dev0.test"}, raw)
	srv.storeMessage("bot@dev0.test", []string{"dev@dev0.test"}, "From: bot@dev0.test\r\nSubject: Other\r\n\r\nBody")

	page := srv.SearchMessages("", 0, 10)
	if page.Total != 2 || changes != 2 {
		t.Fatalf("expected 2 messages and 2 change events, got total=%d changes=%d", page.Total, changes)
	}
	var invID string
	for _, m := range page.Messages {
		if strings.Contains(m.Subject, "Invoice") {
			invID = m.ID
		}
	}
	detail, err := srv.GetMessage(invID)
	if err != nil || len(detail.Attachments) != 1 {
		t.Fatalf("expected 1 attachment on %s, got detail=%+v err=%v", invID, detail, err)
	}
	data, ct, err := srv.GetAttachment(invID, detail.Attachments[0].PartID)
	if err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	if string(data) != "hello world" || !strings.Contains(ct, "text/plain") {
		t.Fatalf("unexpected attachment payload=%q ct=%q", string(data), ct)
	}
	if tags := srv.ListTags(); len(tags) != 0 {
		t.Fatalf("expected empty tags, got %v", tags)
	}
	// Empty or whitespace-only query must NOT wipe the inbox.
	if deleted := srv.DeleteBySearch(""); deleted != 0 {
		t.Fatalf("expected empty DeleteBySearch to delete 0, got %d", deleted)
	}
	if deleted := srv.DeleteBySearch("   "); deleted != 0 {
		t.Fatalf("expected whitespace DeleteBySearch to delete 0, got %d", deleted)
	}
	if rem := srv.SearchMessages("", 0, 10); rem.Total != 2 {
		t.Fatalf("expected both messages preserved after empty DeleteBySearch, got %+v", rem)
	}
	if deleted := srv.DeleteBySearch("Invoice"); deleted != 1 {
		t.Fatalf("expected 1 deleted message, got %d", deleted)
	}
	if rem := srv.SearchMessages("", 0, 10); rem.Total != 1 {
		t.Fatalf("expected 1 remaining message, got %+v", rem)
	}
	if srv.retainedMem <= 0 {
		t.Fatalf("expected positive retainedMem for remaining message, got %d", srv.retainedMem)
	}
	srv.DeleteAll()
	if srv.retainedMem != 0 {
		t.Fatalf("expected retainedMem reset to 0 after DeleteAll, got %d", srv.retainedMem)
	}
}
