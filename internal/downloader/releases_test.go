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

func TestOfficialDownloadPagesIncludesPresetsAndRuntimes(t *testing.T) {
	pages := OfficialDownloadPages()
	for _, id := range []string{"mailpit", "nginx", "php", "mysql", "postgres", "redis", "caddy", "meilisearch", "composer", "node"} {
		u := pages[id]
		if !strings.HasPrefix(u, "https://") {
			t.Fatalf("expected https download page for %q, got %q", id, u)
		}
	}
}

func TestFetchGitHubVerifiedAssetCaddyAndMeilisearch(t *testing.T) {
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	const altSum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/caddy-ok-checksum":
			_, _ = w.Write([]byte(`{"tag_name":"v2.9.1","assets":[` +
				`{"name":"caddy_2.9.1_windows_amd64.zip","browser_download_url":"https://github.com/caddyserver/caddy/releases/download/v2.9.1/caddy_2.9.1_windows_amd64.zip"},` +
				`{"name":"caddy_2.9.1_checksums.txt","browser_download_url":"https://objects.githubusercontent.com/caddy/checksums-ok.txt"}]}`))
		case "/caddy-ok-digest":
			// SHA-512 checksums.txt must fall through to GitHub asset SHA-256 digest.
			_, _ = w.Write([]byte(`{"tag_name":"v2.9.1","assets":[` +
				`{"name":"caddy_2.9.1_windows_amd64.zip","browser_download_url":"https://github.com/caddyserver/caddy/releases/download/v2.9.1/caddy_2.9.1_windows_amd64.zip","digest":"sha256:` + altSum + `"},` +
				`{"name":"caddy_2.9.1_checksums.txt","browser_download_url":"https://objects.githubusercontent.com/caddy/checksums-sha512.txt"}]}`))
		case "/meili-ok":
			_, _ = w.Write([]byte(`{"tag_name":"v1.12.0","assets":[` +
				`{"name":"meilisearch-enterprise-windows-amd64.exe","browser_download_url":"https://github.com/meilisearch/meilisearch/releases/download/v1.12.0/meilisearch-enterprise-windows-amd64.exe","digest":"sha256:` + validSum + `"},` +
				`{"name":"meilisearch-windows-amd64.exe","browser_download_url":"https://github.com/meilisearch/meilisearch/releases/download/v1.12.0/meilisearch-windows-amd64.exe","digest":"sha256:` + altSum + `"}]}`))
		case "/missing-sum":
			_, _ = w.Write([]byte(`{"tag_name":"v2.9.1","assets":[` +
				`{"name":"caddy_2.9.1_windows_amd64.zip","browser_download_url":"https://github.com/caddyserver/caddy/releases/download/v2.9.1/caddy_2.9.1_windows_amd64.zip"}]}`))
		case "/bad-url":
			_, _ = w.Write([]byte(`{"tag_name":"v2.9.1","assets":[` +
				`{"name":"caddy_2.9.1_windows_amd64.zip","browser_download_url":"http://github.com/caddyserver/caddy/releases/download/v2.9.1/caddy_2.9.1_windows_amd64.zip","digest":"sha256:` + validSum + `"}]}`))
		case "/http-500":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	baseRT := http.DefaultTransport
	client := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "objects.githubusercontent.com" {
				if strings.HasSuffix(req.URL.Path, "checksums-sha512.txt") {
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(strings.Repeat("b", 128) + "  caddy_2.9.1_windows_amd64.zip\n")),
						Header:     make(http.Header),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(validSum + "  caddy_2.9.1_windows_amd64.zip\n")),
					Header:     make(http.Header),
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}

	asset, err := fetchGitHubVerifiedAsset(client, srv.URL+"/caddy-ok-checksum", "caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", "https://github.com/caddyserver/caddy/releases/latest")
	if err != nil {
		t.Fatalf("caddy checksum ok: %v", err)
	}
	if asset.Version != "2.9.1" || asset.SHA256 != validSum {
		t.Fatalf("unexpected caddy asset: %+v", asset)
	}

	assetDigest, err := fetchGitHubVerifiedAsset(client, srv.URL+"/caddy-ok-digest", "caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", "https://github.com/caddyserver/caddy/releases/latest")
	if err != nil {
		t.Fatalf("caddy digest fallback ok: %v", err)
	}
	if assetDigest.SHA256 != altSum {
		t.Fatalf("expected SHA-256 digest fallback %s, got %s", altSum, assetDigest.SHA256)
	}

	meili, err := fetchGitHubVerifiedAsset(client, srv.URL+"/meili-ok", "meilisearch", "meilisearch/meilisearch", ".exe", "windows-amd64", "meilisearch-windows-amd64.exe", "checksums.txt", "https://github.com/meilisearch/meilisearch/releases/latest")
	if err != nil {
		t.Fatalf("meilisearch ok: %v", err)
	}
	if !strings.HasSuffix(meili.URL, "/meilisearch-windows-amd64.exe") || meili.SHA256 != altSum {
		t.Fatalf("expected standard meilisearch binary and digest, got %+v", meili)
	}

	if _, err := fetchGitHubVerifiedAsset(client, srv.URL+"/missing-sum", "caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", ""); err == nil {
		t.Fatal("expected fail-closed error when checksum and digest are missing")
	}
	if _, err := fetchGitHubVerifiedAsset(client, srv.URL+"/bad-url", "caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", ""); err == nil {
		t.Fatal("expected error for non-HTTPS asset URL")
	}
	if _, err := fetchGitHubVerifiedAsset(client, srv.URL+"/http-500", "caddy", "caddyserver/caddy", ".zip", "windows_amd64", "", "checksums.txt", ""); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
}

func TestFetchComposer(t *testing.T) {
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	var sum404Body *trackingReadCloser
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ok-inline":
			_, _ = w.Write([]byte(`{"stable":[{"version":"2.8.6","path":"/download/2.8.6/composer.phar","sha256":"` + validSum + `"}]}`))
		case "/ok-sumfile":
			_, _ = w.Write([]byte(`{"stable":[{"version":"2.8.6","path":"/download/2.8.6/composer.phar"}]}`))
		case "/missing-sum":
			_, _ = w.Write([]byte(`{"stable":[{"version":"2.8.7","path":"/download/2.8.7/composer.phar"}]}`))
		case "/bad-path":
			_, _ = w.Write([]byte(`{"stable":[{"version":"2.8.6","path":"/download/../evil.phar","sha256":"` + validSum + `"}]}`))
		case "/http-500":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	baseRT := http.DefaultTransport
	client := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "getcomposer.org" {
				if strings.Contains(req.URL.Path, "2.8.7") {
					sum404Body = &trackingReadCloser{Reader: strings.NewReader("missing")}
					return &http.Response{StatusCode: http.StatusNotFound, Body: sum404Body, Header: make(http.Header)}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(validSum + "  composer.phar\n")),
					Header:     make(http.Header),
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}

	inline, err := fetchComposer(client, srv.URL+"/ok-inline", "https://getcomposer.org", "https://getcomposer.org/download/")
	if err != nil {
		t.Fatalf("composer inline ok: %v", err)
	}
	if inline.Version != "2.8.6" || inline.SHA256 != validSum || inline.URL != "https://getcomposer.org/download/2.8.6/composer.phar" {
		t.Fatalf("unexpected composer inline asset: %+v", inline)
	}

	fromFile, err := fetchComposer(client, srv.URL+"/ok-sumfile", "https://getcomposer.org", "https://getcomposer.org/download/")
	if err != nil {
		t.Fatalf("composer sumfile ok: %v", err)
	}
	if fromFile.SHA256 != validSum {
		t.Fatalf("unexpected composer sumfile checksum: %+v", fromFile)
	}

	if _, err := fetchComposer(client, srv.URL+"/missing-sum", "https://getcomposer.org", ""); err == nil {
		t.Fatal("expected fail-closed error when Composer checksum fetch returns 404")
	}
	if sum404Body == nil || !sum404Body.closed.Load() {
		t.Fatal("expected Composer non-200 checksum body to be closed")
	}
	if _, err := fetchComposer(client, srv.URL+"/bad-path", "https://getcomposer.org", ""); err == nil {
		t.Fatal("expected rejection for traversal path in Composer feed")
	}
	if _, err := fetchComposer(client, srv.URL+"/ok-inline", "http://getcomposer.org", ""); err == nil {
		t.Fatal("expected rejection for non-HTTPS Composer base URL")
	}
	if _, err := fetchComposer(client, srv.URL+"/http-500", "https://getcomposer.org", ""); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
}

func TestFetchNode(t *testing.T) {
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`[
				{"version":"v23.5.0","lts":false,"files":["win-x64-zip"]},
				{"version":"v22.13.0","lts":"Jod","files":["win-x64-zip"]}
			]`))
		case "/missing-sum":
			_, _ = w.Write([]byte(`[{"version":"v22.12.0","lts":"Jod","files":["win-x64-zip"]}]`))
		case "/bad-ver":
			_, _ = w.Write([]byte(`[{"version":"v22.0.0/../evil","lts":"Jod","files":["win-x64-zip"]}]`))
		case "/http-500":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	baseRT := http.DefaultTransport
	client := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "nodejs.org" {
				if strings.Contains(req.URL.Path, "v22.12.0") {
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader("0000000000000000000000000000000000000000000000000000000000000000  other.zip\n")),
						Header:     make(http.Header),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(validSum + "  node-v22.13.0-win-x64.zip\n")),
					Header:     make(http.Header),
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}

	asset, err := fetchNode(client, srv.URL+"/ok", "https://nodejs.org", "https://nodejs.org/en/download")
	if err != nil {
		t.Fatalf("node ok: %v", err)
	}
	if asset.Version != "22.13.0" || asset.SHA256 != validSum || asset.URL != "https://nodejs.org/dist/v22.13.0/node-v22.13.0-win-x64.zip" {
		t.Fatalf("unexpected node asset (should prefer LTS): %+v", asset)
	}

	if _, err := fetchNode(client, srv.URL+"/missing-sum", "https://nodejs.org", ""); err == nil {
		t.Fatal("expected fail-closed error when Node checksum missing")
	}
	if _, err := fetchNode(client, srv.URL+"/bad-ver", "https://nodejs.org", ""); err == nil {
		t.Fatal("expected error for invalid Node version string")
	}
	if _, err := fetchNode(client, srv.URL+"/ok", "http://nodejs.org", ""); err == nil {
		t.Fatal("expected error for non-HTTPS Node base URL")
	}
	if _, err := fetchNode(client, srv.URL+"/http-500", "https://nodejs.org", ""); err == nil {
		t.Fatal("expected error on HTTP 500")
	}
}

func TestMultiOSFeedsAndNoUnverifiedRedisFallback(t *testing.T) {
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"

	// Platform normalization covers windows/darwin/linux + amd64/arm64.
	for _, tc := range []struct {
		goos, goarch, wantOS, wantArch string
	}{
		{"windows", "amd64", "windows", "amd64"},
		{"darwin", "arm64", "darwin", "arm64"},
		{"linux", "aarch64", "linux", "arm64"},
		{"darwin", "x64", "darwin", "amd64"},
	} {
		gotOS, gotArch, err := normalizeReleasePlatform(tc.goos, tc.goarch)
		if err != nil || gotOS != tc.wantOS || gotArch != tc.wantArch {
			t.Fatalf("normalize(%s,%s)=(%s,%s,%v)", tc.goos, tc.goarch, gotOS, gotArch, err)
		}
	}
	if _, _, err := normalizeReleasePlatform("plan9", "amd64"); err == nil {
		t.Fatal("expected unsupported OS rejected")
	}

	// Official pages adapt for darwin/linux.
	if p := OfficialDownloadPagesForOS("darwin")["php"]; !strings.Contains(p, "php.net/downloads") {
		t.Fatalf("unexpected darwin PHP download page: %q", p)
	}
	if p := OfficialDownloadPagesForOS("linux")["postgres"]; !strings.Contains(p, "postgresql.org/download/linux") {
		t.Fatalf("unexpected linux Postgres download page: %q", p)
	}

	// Redis on darwin/linux fails closed without an unverified fallback.
	if _, err := ResolveLatestReleaseForPlatform("redis", "darwin", "arm64"); err == nil {
		t.Fatal("expected redis darwin/arm64 to fail closed")
	}

	// fetchGitHubZip must fail closed when checksumAsset is empty (no unverified Redis fallback).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v7.4.0","assets":[{"name":"redis-windows-x64.zip","browser_download_url":"https://github.com/redis-windows/redis-windows/releases/download/v7.4.0/redis-windows-x64.zip"}]}`))
	}))
	defer srv.Close()
	if _, err := fetchGitHubZip(srv.Client(), srv.URL, "redis", "redis-windows/redis-windows", "windows-x64", "", ""); err == nil {
		t.Fatal("expected fetchGitHubZip to fail closed when checksum asset is empty")
	}

	// Manifest feeds for PHP/MySQL/Postgres/Nginx enforce OS/arch match, HTTPS allowlist, and SHA-256.
	baseRT := http.DefaultTransport
	feedClient := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/php-ok.json":
				body := `{"serviceId":"php","releases":[` +
					`{"version":"8.4.2","os":"darwin","arch":"arm64","url":"https://www.php.net/distributions/php-8.4.2-darwin-arm64.tar.gz","sha256":"` + validSum + `"},` +
					`{"version":"8.4.2","os":"linux","arch":"arm64","url":"https://www.php.net/distributions/php-8.4.2-linux-arm64.tar.gz","sha256":"` + validSum + `"}]}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			case "/php-nosum.json":
				body := `{"serviceId":"php","releases":[{"version":"8.4.2","os":"darwin","arch":"arm64","url":"https://www.php.net/distributions/php-8.4.2.tar.gz","sha256":""}]}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			case "/php-badhost.json":
				body := `{"serviceId":"php","releases":[{"version":"8.4.2","os":"darwin","arch":"arm64","url":"https://evil.example/php.tar.gz","sha256":"` + validSum + `"}]}`
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}
	phpAsset, err := fetchManifestFeed(feedClient, "https://raw.githubusercontent.com/php-ok.json", "php", "darwin", "arm64", "https://www.php.net/downloads.php", runtimeManifestFeeds["php"].allowedHosts...)
	if err != nil {
		t.Fatalf("fetchManifestFeed php darwin/arm64: %v", err)
	}
	if phpAsset.Version != "8.4.2" || phpAsset.OS != "darwin" || phpAsset.Arch != "arm64" || phpAsset.SHA256 != validSum {
		t.Fatalf("unexpected php manifest asset: %+v", phpAsset)
	}
	if _, err := fetchManifestFeed(feedClient, "https://raw.githubusercontent.com/php-nosum.json", "php", "darwin", "arm64", "", runtimeManifestFeeds["php"].allowedHosts...); err == nil {
		t.Fatal("expected manifest feed without SHA-256 to fail closed")
	}
	if _, err := fetchManifestFeed(feedClient, "https://raw.githubusercontent.com/php-badhost.json", "php", "darwin", "arm64", "", runtimeManifestFeeds["php"].allowedHosts...); err == nil {
		t.Fatal("expected manifest feed with untrusted host to fail closed")
	}

	// Node.js darwin/arm64 resolves osx-arm64-tar archive and verifies SHASUMS256.txt.
	nodeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"version":"v22.13.0","lts":"Jod","files":["osx-arm64-tar"]}]`))
	}))
	defer nodeSrv.Close()
	nodeClient := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Host == "nodejs.org" {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(validSum + "  node-v22.13.0-darwin-arm64.tar.gz\n")),
					Header:     make(http.Header),
				}, nil
			}
			return baseRT.RoundTrip(req)
		}),
	}
	darwinNode, err := fetchNodeForPlatform(nodeClient, nodeSrv.URL, "https://nodejs.org", "darwin", "arm64", "https://nodejs.org/en/download")
	if err != nil {
		t.Fatalf("fetchNodeForPlatform darwin/arm64: %v", err)
	}
	if darwinNode.OS != "darwin" || darwinNode.Arch != "arm64" || !strings.HasSuffix(darwinNode.URL, "node-v22.13.0-darwin-arm64.tar.gz") {
		t.Fatalf("unexpected darwin node asset: %+v", darwinNode)
	}
}
