package downloader

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseChecksumForFile(t *testing.T) {
	want := "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	sample := strings.Join([]string{
		want + "  mailpit-windows-amd64.zip",
		"0000000000000000000000000000000000000000000000000000000000000000  other.zip",
		"1111111111111111111111111111111111111111111111111111111111111111  fake-mailpit-windows-amd64.zip",
		"zzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz  badhex.zip",
		want + " *./star.zip",
	}, "\n")
	if got := parseChecksumForFile(sample, "mailpit-windows-amd64.zip"); got != want {
		t.Fatalf("unexpected checksum: %q", got)
	}
	if got := parseChecksumForFile(sample, "star.zip"); got != want {
		t.Fatalf("expected exact match after stripping * and ./, got %q", got)
	}
	if empty := parseChecksumForFile(sample, "missing.zip"); empty != "" {
		t.Fatalf("expected empty, got %q", empty)
	}
	if empty := parseChecksumForFile(sample, "badhex.zip"); empty != "" {
		t.Fatalf("expected empty for invalid hex, got %q", empty)
	}
	// Ensure substring match does not falsely succeed.
	if empty := parseChecksumForFile("1111111111111111111111111111111111111111111111111111111111111111  prefix-mailpit.zip\n", "mailpit.zip"); empty != "" {
		t.Fatalf("expected substring mismatch to return empty, got %q", empty)
	}
}

type trackingReadCloser struct {
	io.Reader
	closed atomic.Bool
}

func (tr *trackingReadCloser) Close() error {
	tr.closed.Store(true)
	return nil
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchGitHubZipClosesNon200ChecksumFailsClosedAndCapsAPIResponse(t *testing.T) {
	var checksumBody *trackingReadCloser
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rel-404":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","assets":[{"name":"app-windows-amd64.zip","browser_download_url":"https://github.com/org/repo/releases/download/v1.2.3/app-windows-amd64.zip"},{"name":"checksums.txt","browser_download_url":"https://objects.githubusercontent.com/org/repo/checksums-404.txt"}]}`))
		case "/rel-ok":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","assets":[{"name":"app-windows-amd64.zip","browser_download_url":"https://github.com/org/repo/releases/download/v1.2.3/app-windows-amd64.zip"},{"name":"checksums.txt","browser_download_url":"https://objects.githubusercontent.com/org/repo/checksums-ok.txt"}]}`))
		case "/rel-badhost":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.2.3","assets":[{"name":"app-windows-amd64.zip","browser_download_url":"https://example.invalid/app-windows-amd64.zip"}]}`))
		case "/huge":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tag_name":"v1.0.0","pad":"` + strings.Repeat("a", 5<<20) + `"}`))
		}
	}))
	defer srv.Close()

	baseRT := http.DefaultTransport
	client := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "objects.githubusercontent.com" {
				if strings.HasSuffix(req.URL.Path, "checksums-404.txt") {
					checksumBody = &trackingReadCloser{Reader: strings.NewReader("not found")}
					return &http.Response{StatusCode: http.StatusNotFound, Body: checksumBody, Header: make(http.Header)}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(validSum + "  app-windows-amd64.zip\n")),
					Header:     make(http.Header),
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}

	// Non-200 checksum must close body AND fail closed.
	if _, err := fetchGitHubZip(client, srv.URL+"/rel-404", "mailpit", "org/repo", "windows-amd64", "checksums.txt", "https://github.com/org/repo/releases/latest"); err == nil {
		t.Fatalf("expected fail-closed error on non-200 checksum fetch")
	}
	if checksumBody == nil || !checksumBody.closed.Load() {
		t.Fatalf("expected non-200 checksum response body to be closed")
	}

	// Valid GitHub asset and checksum succeed.
	asset, err := fetchGitHubZip(client, srv.URL+"/rel-ok", "mailpit", "org/repo", "windows-amd64", "checksums.txt", "https://github.com/org/repo/releases/latest")
	if err != nil {
		t.Fatalf("fetchGitHubZip ok: %v", err)
	}
	if asset.Version != "1.2.3" || asset.SHA256 != validSum {
		t.Fatalf("unexpected asset: %#v", asset)
	}

	// Untrusted host must be rejected.
	if _, err := fetchGitHubZip(client, srv.URL+"/rel-badhost", "mailpit", "org/repo", "windows-amd64", "", "https://github.com/org/repo/releases/latest"); err == nil {
		t.Fatalf("expected rejection for non-GitHub browser_download_url")
	}

	if _, err := fetchGitHubZip(srv.Client(), srv.URL+"/huge", "mailpit", "org/repo", "windows-amd64", "", "https://github.com/org/repo/releases/latest"); err == nil {
		t.Fatalf("expected error decoding capped >4 MiB GitHub release response")
	}
}
