package downloader

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func FuzzRuntimeFeedAndZipPath(f *testing.F) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	sampleFeed := []byte(`{"serviceId":"php","releases":[{"version":"8.4.5","os":"windows","arch":"amd64","url":"https://windows.php.net/downloads/php.zip","sha256":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}]}`)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, sampleFeed))

	f.Add(sampleFeed, sig, "php/php.exe", "https://windows.php.net/php-8.4.5.tar.gz", "")
	f.Add([]byte(`{}`), "invalid-sig", "../../etc/passwd", "http://evil.test/a.zip", "zip")
	f.Add([]byte(`not-json`), "", `..\windows\system32\evil.dll`, "https://example.com/tool.tar.xz", "")
	f.Add([]byte{}, "", "C:\\abs\\path.exe", "ftp://host/file.tgz", "binary")
	f.Add(sampleFeed, "", "dir/file:stream", "https://example.com/bin", "exe")
	f.Add(sampleFeed, sig, "ok/sub/file.phar", "file.zip", "tar.gz")

	f.Fuzz(func(t *testing.T, feedBytes []byte, sigText, entryPath, rawURL, hint string) {
		if len(feedBytes) > 32<<10 || len(sigText) > 2<<10 || len(entryPath) > 2<<10 || len(rawURL) > 2<<10 {
			return
		}
		_ = VerifyRuntimeFeedSignature(feedBytes, sigText, pub)
		var manifest RuntimeFeedManifest
		_ = json.Unmarshal(feedBytes, &manifest)

		_, _ = ParseEd25519PublicKey(sigText)
		_ = DetectArchiveFormat(rawURL, hint)
		_ = artifactBaseName(rawURL)
		_, _ = validateSingleBinaryName(entryPath)

		clean, err := validateZipEntryName(entryPath)
		if err == nil {
			if strings.Contains(clean, "..") {
				for _, seg := range strings.Split(clean, "/") {
					if seg == ".." {
						t.Fatalf("validateZipEntryName(%q) allowed traversal segment in %q", entryPath, clean)
					}
				}
			}
			if strings.HasPrefix(clean, "/") || strings.ContainsRune(clean, '\x00') || strings.Contains(clean, ":") {
				t.Fatalf("validateZipEntryName(%q) returned unsafe path %q", entryPath, clean)
			}
		}
	})
}
