package mailpit

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestExtractQuickActionsOTPAndLinks(t *testing.T) {
	text := "Your verification code is: 482910\nOr click https://myapp.test/verify-email?token=abc123 to continue."
	actions := ExtractQuickActions(text, "")
	if len(actions) < 2 {
		t.Fatalf("expected at least 2 actions, got %+v", actions)
	}
	if actions[0].Kind != "otp" || actions[0].Value != "482910" {
		t.Fatalf("expected OTP 482910, got %+v", actions[0])
	}
	if actions[1].Kind != "link" || actions[1].Label != "Verify link" {
		t.Fatalf("expected verify link, got %+v", actions[1])
	}
}

func TestGetHeadersAndDownloadAttachment(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/message/abc123/headers":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"X-Mailer":["dev0-test"],"From":["sender@example.test"]}`))
		case "/api/v1/message/abc123/part/1.2":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("hello attachment"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	headers, err := GetHeaders(srv.URL, "abc123")
	if err != nil {
		t.Fatalf("GetHeaders: %v", err)
	}
	if len(headers["X-Mailer"]) != 1 || headers["X-Mailer"][0] != "dev0-test" {
		t.Fatalf("unexpected headers: %+v", headers)
	}

	data, ct, err := DownloadAttachment(srv.URL, "abc123", "1.2")
	if err != nil {
		t.Fatalf("DownloadAttachment: %v", err)
	}
	if string(data) != "hello attachment" || ct != "text/plain" {
		t.Fatalf("unexpected attachment: %q %q", string(data), ct)
	}

	if _, _, err := DownloadAttachment(srv.URL, "../evil", "1"); err == nil {
		t.Fatalf("expected traversal rejection")
	}
}
