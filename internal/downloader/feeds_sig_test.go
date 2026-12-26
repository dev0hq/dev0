package downloader

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestVerifyRuntimeFeedSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	feed := []byte(`{"serviceId":"php","releases":[{"version":"8.4.2","os":"linux","arch":"amd64","url":"https://www.php.net/php.tar.xz","sha256":"` + strings.Repeat("a", 64) + `"}]}`)
	sig := ed25519.Sign(priv, feed)

	// Valid base64 signature passes.
	if err := VerifyRuntimeFeedSignature(feed, base64.StdEncoding.EncodeToString(sig), pub); err != nil {
		t.Fatalf("expected valid base64 sig to pass, got %v", err)
	}
	// Valid hex signature passes.
	if err := VerifyRuntimeFeedSignature(feed, hex.EncodeToString(sig), pub); err != nil {
		t.Fatalf("expected valid hex sig to pass, got %v", err)
	}
	// Tampered feed fails closed.
	tampered := append([]byte(nil), feed...)
	tampered[0] = ' '
	if err := VerifyRuntimeFeedSignature(tampered, base64.StdEncoding.EncodeToString(sig), pub); err == nil {
		t.Fatal("expected tampered feed rejected")
	}
	// Wrong key fails closed.
	if err := VerifyRuntimeFeedSignature(feed, base64.StdEncoding.EncodeToString(sig), otherPub); err == nil {
		t.Fatal("expected wrong key rejected")
	}
	// Missing/empty/malformed/short signatures fail closed.
	for _, bad := range []string{"", "   ", "not-valid!!!", base64.StdEncoding.EncodeToString(sig[:16])} {
		if err := VerifyRuntimeFeedSignature(feed, bad, pub); err == nil {
			t.Fatalf("expected rejection for bad sig %q", bad)
		}
	}
	// Nil key fails closed.
	if err := VerifyRuntimeFeedSignature(feed, base64.StdEncoding.EncodeToString(sig), nil); err == nil {
		t.Fatal("expected nil key rejected")
	}
}

func TestParseEd25519PublicKeyFormats(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})

	if got, err := ParseEd25519PublicKey(""); err != nil || got != nil {
		t.Fatalf("empty key: got=(%v,%v), want=(nil,nil)", got, err)
	}
	if got, err := ParseEd25519PublicKey(base64.StdEncoding.EncodeToString(pub)); err != nil || !pub.Equal(got) {
		t.Fatalf("raw key failed: err=%v", err)
	}
	if got, err := ParseEd25519PublicKey(base64.StdEncoding.EncodeToString(der)); err != nil || !pub.Equal(got) {
		t.Fatalf("der key failed: err=%v", err)
	}
	if got, err := ParseEd25519PublicKey(base64.StdEncoding.EncodeToString(pemBytes)); err != nil || !pub.Equal(got) {
		t.Fatalf("pem key failed: err=%v", err)
	}
	if _, err := ParseEd25519PublicKey("%%%bad%%%"); err == nil {
		t.Fatal("expected invalid base64 rejected")
	}
}

func TestFetchManifestFeedSignedEnforcement(t *testing.T) {
	const validSum = "9d2c3cff5066130b4ec441a6d4e8bc53bc291ad9eaaab640ae120f912d708d27"
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	feedBody := `{"serviceId":"php","releases":[{"version":"8.4.2","os":"linux","arch":"amd64","url":"https://www.php.net/distributions/php-8.4.2.tar.xz","sha256":"` + validSum + `"}]}`
	validSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(feedBody)))
	tamperedBody := strings.Replace(feedBody, "8.4.2", "8.4.9", 1)

	client := &http.Client{
		Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
			switch req.URL.Path {
			case "/ok.json":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(feedBody)), Header: make(http.Header)}, nil
			case "/ok.json.sig":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(validSig)), Header: make(http.Header)}, nil
			case "/tampered.json":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tamperedBody)), Header: make(http.Header)}, nil
			case "/tampered.json.sig":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(validSig)), Header: make(http.Header)}, nil
			case "/nosig.json":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(feedBody)), Header: make(http.Header)}, nil
			case "/nosig.json.sig":
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("missing")), Header: make(http.Header)}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
		}),
	}
	hosts := runtimeManifestFeeds["php"].allowedHosts

	// Valid signed feed succeeds.
	asset, err := fetchManifestFeedSigned(client, "https://raw.githubusercontent.com/ok.json", "", pub, true, "php", "linux", "amd64", "https://www.php.net", hosts...)
	if err != nil {
		t.Fatalf("expected valid signed feed to succeed, got %v", err)
	}
	if asset.Version != "8.4.2" || asset.SHA256 != validSum {
		t.Fatalf("unexpected asset: %+v", asset)
	}

	// Tampered feed fails closed.
	if _, err := fetchManifestFeedSigned(client, "https://raw.githubusercontent.com/tampered.json", "", pub, true, "php", "linux", "amd64", "", hosts...); err == nil {
		t.Fatal("expected tampered signed feed rejected")
	}
	// Missing signature (404) fails closed.
	if _, err := fetchManifestFeedSigned(client, "https://raw.githubusercontent.com/nosig.json", "", pub, true, "php", "linux", "amd64", "", hosts...); err == nil {
		t.Fatal("expected missing signature rejected")
	}
	// requireSig with nil key fails closed.
	if _, err := fetchManifestFeedSigned(client, "https://raw.githubusercontent.com/ok.json", "", nil, true, "php", "linux", "amd64", "", hosts...); err == nil {
		t.Fatal("expected requireSig with nil key rejected")
	}

	// Integration: RuntimeFeedPublicKeyBase64 triggers fail-closed verification in fetchManifestFeed.
	orig := RuntimeFeedPublicKeyBase64
	t.Cleanup(func() { RuntimeFeedPublicKeyBase64 = orig })
	RuntimeFeedPublicKeyBase64 = base64.StdEncoding.EncodeToString(pub)
	if _, err := fetchManifestFeed(client, "https://raw.githubusercontent.com/ok.json", "php", "linux", "amd64", "", hosts...); err != nil {
		t.Fatalf("fetchManifestFeed with valid pinned key failed: %v", err)
	}
	if _, err := fetchManifestFeed(client, "https://raw.githubusercontent.com/nosig.json", "php", "linux", "amd64", "", hosts...); err == nil {
		t.Fatal("fetchManifestFeed with pinned key should reject missing .sig")
	}
	RuntimeFeedPublicKeyBase64 = "bad-key!!!"
	if _, err := fetchManifestFeed(client, "https://raw.githubusercontent.com/ok.json", "php", "linux", "amd64", "", hosts...); err == nil {
		t.Fatal("fetchManifestFeed with malformed pinned key should fail closed")
	}
}
