package mailpit

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestMailpitClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/messages":
			_, _ = w.Write([]byte(`{"messages":[{"ID":"m1","From":{"Name":"App","Address":"no-reply@test"},"To":[{"Address":"dev@test"}],"Subject":"Welcome","Snippet":"Hi!","Read":false,"Created":"2026-01-01T00:00:00Z","Size":128}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/message/m1":
			_, _ = w.Write([]byte(`{"ID":"m1","From":{"Address":"no-reply@test"},"To":[{"Address":"dev@test"}],"Subject":"Welcome","Text":"Hello world","HTML":"<p>Hello world</p>"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/messages":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	list, err := ListMessages(srv.URL, 10)
	if err != nil || len(list) != 1 || list[0].Subject != "Welcome" {
		t.Fatalf("unexpected list: %+v (%v)", list, err)
	}
	detail, err := GetMessage(srv.URL, "m1")
	if err != nil || detail.Text != "Hello world" {
		t.Fatalf("unexpected detail: %+v (%v)", detail, err)
	}
	if err := DeleteAll(srv.URL); err != nil {
		t.Fatalf("DeleteAll failed: %v", err)
	}
}

func TestMailpitRejectsBadSchemePathTraversalAndDeleteRedirect(t *testing.T) {
	if _, err := ListMessages("file:///etc/passwd", 10); err == nil {
		t.Fatal("expected file:// scheme rejected")
	}
	if _, err := GetMessage("http://127.0.0.1:8025", "../secret"); err == nil {
		t.Fatal("expected traversal id rejected")
	}
	if _, err := GetMessage("http://127.0.0.1:8025", "m1?foo=bar"); err == nil {
		t.Fatal("expected query injection id rejected")
	}
	if _, err := GetMessage("http://127.0.0.1:8025", `m1\m2`); err == nil {
		t.Fatal("expected backslash id rejected")
	}

	redirCalled := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/wipe", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	if err := DeleteAll(srv.URL); err == nil {
		t.Fatal("expected redirect on DeleteAll rejected")
	}
	if redirCalled {
		t.Fatal("DeleteAll followed redirect unexpectedly")
	}

	// Oversized Mailpit response decodes safely (returns 0 instead of unbounded read).
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"unread": 5, "pad": "` + strings.Repeat("a", 2<<20) + `"}`))
	}))
	defer big.Close()
	u, _ := url.Parse(big.URL)
	port, _ := strconv.Atoi(u.Port())
	if got := UnreadCount(port); got != 0 {
		t.Fatalf("expected 0 on truncated oversized Mailpit JSON, got %d", got)
	}
}
