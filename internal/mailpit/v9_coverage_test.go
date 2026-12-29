package mailpit

import (
	"fmt"
	"strings"
	"testing"
)

func TestV9SMTPFallbackMIMECRUDAndCaps(t *testing.T) {
	srv := NewSMTPFallbackServer()
	changes := 0
	unregister := srv.SetOnChange(func() { changes++ })
	defer unregister()

	rawMIME := strings.Join([]string{
		"From: Alice <alice@example.test>",
		"To: Bob <bob@example.test>",
		"Subject: Invoice #42",
		"Message-ID: <inv-42@example.test>",
		"MIME-Version: 1.0",
		"Content-Type: multipart/mixed; boundary=b42",
		"",
		"--b42",
		"Content-Type: text/plain; charset=utf-8",
		"Content-Transfer-Encoding: quoted-printable",
		"",
		"Hello=20Bob!",
		"--b42",
		"Content-Type: text/html; charset=utf-8",
		"",
		"<p>Hello <b>Bob</b></p>",
		"--b42",
		"Content-Type: text/plain; name=\"note.txt\"",
		"Content-Disposition: attachment; filename=\"note.txt\"",
		"Content-Transfer-Encoding: base64",
		"",
		"aGVsbG8=",
		"--b42--",
	}, "\r\n")

	srv.storeMessage("alice@example.test", []string{"bob@example.test"}, rawMIME)
	if changes != 1 {
		t.Fatalf("expected 1 onChange notification, got %d", changes)
	}
	page := srv.SearchMessages("Invoice", 0, 10)
	if page.Total != 1 || len(page.Messages) != 1 {
		t.Fatalf("expected 1 search result, got %+v", page)
	}
	id := page.Messages[0].ID

	detail, err := srv.GetMessage(id)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if !strings.Contains(detail.Text, "Hello Bob!") {
		t.Fatalf("expected decoded quoted-printable text, got %q", detail.Text)
	}
	if !strings.Contains(detail.HTML, "<b>Bob</b>") {
		t.Fatalf("expected HTML part, got %q", detail.HTML)
	}
	if len(detail.Attachments) != 1 || detail.Attachments[0].FileName != "note.txt" {
		t.Fatalf("expected 1 note.txt attachment, got %+v", detail.Attachments)
	}

	if err := srv.MarkRead(id, true); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if srv.Status().UnreadCount != 0 {
		t.Fatalf("expected 0 unread after MarkRead(true), got %d", srv.Status().UnreadCount)
	}

	headers, err := srv.GetHeaders(id)
	if err != nil || len(headers["Subject"]) == 0 {
		t.Fatalf("expected Subject header, got %+v err=%v", headers, err)
	}
	if err := srv.Delete(id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if srv.Status().MessageCount != 0 {
		t.Fatalf("expected 0 messages after Delete, got %d", srv.Status().MessageCount)
	}

	// Enforce maxSMTPMessages ring cap.
	for i := 0; i < maxSMTPMessages+15; i++ {
		srv.storeMessage("bot@test", []string{"dev@test"}, fmt.Sprintf("Subject: msg-%d\r\n\r\nbody", i))
	}
	if st := srv.Status(); st.MessageCount != maxSMTPMessages {
		t.Fatalf("expected cap %d retained messages, got %d", maxSMTPMessages, st.MessageCount)
	}
	srv.DeleteAll()
	if st := srv.Status(); st.MessageCount != 0 || st.UnreadCount != 0 {
		t.Fatalf("expected empty server after DeleteAll, got %+v", st)
	}
}
