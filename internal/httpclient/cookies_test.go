package httpclient

import (
	"testing"
	"time"
)

func TestIsSensitiveCookie(t *testing.T) {
	sensitive := []struct {
		name     string
		httpOnly bool
	}{
		{"PHPSESSID", false},
		{"laravel_session", false},
		{"auth_token", false},
		{"jwt", false},
		{"XSRF-TOKEN", false},
		{"csrf", false},
		{"sid", false},
		{"connect.sid", false},
		{"plain_pref", true}, // HttpOnly forces sensitive
	}
	for _, tc := range sensitive {
		if !IsSensitiveCookie(tc.name, tc.httpOnly) {
			t.Errorf("expected IsSensitiveCookie(%q, %v) = true", tc.name, tc.httpOnly)
		}
	}
	for _, name := range []string{"theme", "locale", "sidebar_open"} {
		if IsSensitiveCookie(name, false) {
			t.Errorf("expected IsSensitiveCookie(%q, false) = false", name)
		}
	}
}

func TestParseSetCookieAndMatchURL(t *testing.T) {
	now := time.Now().UTC()
	futureExp := now.Add(24 * time.Hour).Format("Mon, 02 Jan 2006 15:04:05 GMT")
	lines := []string{
		"session_id=abc123; Path=/api; HttpOnly; Secure; SameSite=Lax; Expires=" + futureExp,
		"theme=dark; Path=/; Max-Age=3600",
		"old=bye; Path=/; Max-Age=-1",
	}
	parsed := ParseSetCookieHeaders("https://app.test/api/v1/profile", lines)
	if len(parsed) != 3 {
		t.Fatalf("expected 3 parsed cookies, got %d: %+v", len(parsed), parsed)
	}

	httpMatches := MatchCookiesForURL("http://app.test/api/v1/orders", parsed, now)
	if got := FormatCookieHeader(httpMatches); got != "theme=dark" {
		t.Fatalf("expected only non-secure theme cookie on http://, got %q", got)
	}

	httpsMatches := MatchCookiesForURL("https://app.test/api/v1/orders", parsed, now)
	if got := FormatCookieHeader(httpsMatches); got != "session_id=abc123; theme=dark" {
		t.Fatalf("expected path-sorted cookies on https://, got %q", got)
	}

	otherHost := MatchCookiesForURL("https://other.test/api/v1", parsed, now)
	if len(otherHost) != 0 {
		t.Fatalf("expected no cookies for unrelated host, got %+v", otherHost)
	}
}
