package downloader

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
)

func TestValidateServiceID(t *testing.T) {
	for _, good := range []string{"mailpit", "php-8", "db_1", "a", strings.Repeat("a", 32)} {
		if err := ValidateServiceID(good); err != nil {
			t.Errorf("expected valid service id %q, got %v", good, err)
		}
	}
	for _, bad := range []string{"", "Mailpit", "-bad", "_bad", "../evil", "a/b", strings.Repeat("a", 33), "a.b"} {
		if err := ValidateServiceID(bad); err == nil {
			t.Errorf("expected rejection for service id %q", bad)
		}
	}
}

func TestExtractZipSafeBlocksZipSlip(t *testing.T) {
	zipFile := filepath.Join(t.TempDir(), "bad.zip")
	f, err := os.Create(zipFile)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../evil.txt")
	if err != nil {
		t.Fatalf("zip create entry: %v", err)
	}
	_, _ = w.Write([]byte("pwned"))
	_ = zw.Close()
	_ = f.Close()

	err = ExtractZipSafe(zipFile, filepath.Join(t.TempDir(), "out"))
	if err == nil || !strings.Contains(err.Error(), "unsafe zip entry") {
		t.Fatalf("expected zip-slip rejection, got %v", err)
	}
}

func TestExtractZipSafeBlocksSymlinksADSAndDriveLetters(t *testing.T) {
	for _, badName := range []string{`C:\evil.txt`, `C:evil.txt`, `file.txt:stream`, `/abs/evil.txt`, `..\win.txt`} {
		zf := makeZip(t, map[string]string{badName: "bad"})
		if err := ExtractZipSafe(zf, filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "unsafe zip entry") {
			t.Fatalf("expected rejection for %q, got %v", badName, err)
		}
	}

	// Symlink entry rejection.
	symZip := filepath.Join(t.TempDir(), "sym.zip")
	f, err := os.Create(symZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	hdr := &zip.FileHeader{Name: "link"}
	hdr.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("../outside"))
	_ = zw.Close()
	_ = f.Close()
	if err := ExtractZipSafe(symZip, filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink entry rejection, got %v", err)
	}
}

func TestExtractZipSafeExtractsNormalFile(t *testing.T) {
	zipFile := filepath.Join(t.TempDir(), "ok.zip")
	f, _ := os.Create(zipFile)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("bin/tool.txt")
	_, _ = w.Write([]byte("hello"))
	_ = zw.Close()
	_ = f.Close()

	dest := filepath.Join(t.TempDir(), "out")
	if err := ExtractZipSafe(zipFile, dest); err != nil {
		t.Fatalf("ExtractZipSafe: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "bin", "tool.txt"))
	if err != nil || string(got) != "hello" {
		t.Fatalf("unexpected content: %q err=%v", string(got), err)
	}
	if zipEntryMode("bin/tool.txt") != 0o644 || zipEntryMode("bin/app.exe") != 0o755 || zipEntryMode("run.ps1") != 0o755 {
		t.Fatalf("unexpected zipEntryMode results")
	}
}

func makeZip(t *testing.T, entries map[string]string) string {
	t.Helper()
	zipFile := filepath.Join(t.TempDir(), "test.zip")
	f, err := os.Create(zipFile)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatalf("write entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}
	return zipFile
}

func TestExtractZipSafeEnforcesLimitsAndNoPartialFiles(t *testing.T) {
	// Entry count cap.
	zCount := makeZip(t, map[string]string{"a.txt": "1", "b.txt": "2", "c.txt": "3"})
	destCount := filepath.Join(t.TempDir(), "out-count")
	if err := extractZipSafeWithLimits(zCount, destCount, 2, 1024, 1024); err == nil || !strings.Contains(err.Error(), "too many entries") {
		t.Fatalf("expected entry limit error, got %v", err)
	}
	if _, err := os.Stat(destCount); !os.IsNotExist(err) {
		t.Fatalf("expected destination untouched on entry cap failure, stat err=%v", err)
	}

	// Per-file size cap.
	zFile := makeZip(t, map[string]string{"ok.txt": "hi", "big.txt": strings.Repeat("x", 20)})
	destFile := filepath.Join(t.TempDir(), "out-file")
	if err := extractZipSafeWithLimits(zFile, destFile, 10, 10, 1024); err == nil || !strings.Contains(err.Error(), "max file size") {
		t.Fatalf("expected per-file limit error, got %v", err)
	}
	if _, err := os.Stat(destFile); !os.IsNotExist(err) {
		t.Fatalf("expected no partial files in destination on per-file cap failure, stat err=%v", err)
	}

	// Total size cap across multiple files.
	zTotal := makeZip(t, map[string]string{"a.txt": strings.Repeat("a", 8), "b.txt": strings.Repeat("b", 8)})
	destTotal := filepath.Join(t.TempDir(), "out-total")
	if err := extractZipSafeWithLimits(zTotal, destTotal, 10, 10, 12); err == nil || !strings.Contains(err.Error(), "max total") {
		t.Fatalf("expected total limit error, got %v", err)
	}
	if _, err := os.Stat(destTotal); !os.IsNotExist(err) {
		t.Fatalf("expected no partial files in destination on total cap failure, stat err=%v", err)
	}

	// Existing destination directory preserves unrelated files.
	existing := t.TempDir()
	if err := os.WriteFile(filepath.Join(existing, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatalf("seed keep.txt: %v", err)
	}
	zMerge := makeZip(t, map[string]string{"sub/new.txt": "new"})
	if err := ExtractZipSafe(zMerge, existing); err != nil {
		t.Fatalf("ExtractZipSafe into existing dir: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(existing, "keep.txt")); err != nil || string(b) != "keep" {
		t.Fatalf("existing file lost: %q err=%v", string(b), err)
	}
	if b, err := os.ReadFile(filepath.Join(existing, "sub", "new.txt")); err != nil || string(b) != "new" {
		t.Fatalf("extracted file missing: %q err=%v", string(b), err)
	}
}

func TestDownloadAndExtractZipSecurityChecks(t *testing.T) {
	if _, err := DownloadAndExtractZipContext(context.Background(), "http://example.invalid/a.zip", "", filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected https rejection, got %v", err)
	}
	if _, err := DownloadAndExtractZipContext(context.Background(), "https://user:pass@example.invalid/a.zip", strings.Repeat("a", 64), filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "userinfo") {
		t.Fatalf("expected userinfo rejection, got %v", err)
	}
	if _, err := DownloadAndExtractZipContext(context.Background(), "https://127.0.0.1/a.zip", strings.Repeat("a", 64), filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected loopback IP rejection, got %v", err)
	}
	if _, err := DownloadAndExtractZipContext(context.Background(), "https://example.invalid/a.zip", "", filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "64-character hex") {
		t.Fatalf("expected empty SHA-256 rejection, got %v", err)
	}
	if _, err := DownloadAndExtractZipContext(context.Background(), "https://example.invalid/a.zip", strings.Repeat("z", 64), filepath.Join(t.TempDir(), "out")); err == nil || !strings.Contains(err.Error(), "hex") {
		t.Fatalf("expected malformed SHA-256 rejection, got %v", err)
	}
}

func TestDownloadAndExtractZipWithClientVerifiesSHA256AndRedirects(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("tool.txt")
	_, _ = w.Write([]byte("verified"))
	_ = zw.Close()
	payload := buf.Bytes()
	sumBytes := sha256.Sum256(payload)
	validSum := hex.EncodeToString(sumBytes[:])

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.zip":
			_, _ = w.Write(payload)
		case "/redir-http":
			http.Redirect(w, r, "http://example.invalid/ok.zip", http.StatusFound)
		}
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "out")
	gotSum, err := downloadAndExtractZipWithClient(context.Background(), srv.Client(), srv.URL+"/ok.zip", validSum, dest, maxArchiveBytes, true)
	if err != nil || gotSum != validSum {
		t.Fatalf("expected verified extract, sum=%q err=%v", gotSum, err)
	}
	data, err := os.ReadFile(filepath.Join(dest, "tool.txt"))
	if err != nil || string(data) != "verified" {
		t.Fatalf("unexpected extracted content: %q err=%v", string(data), err)
	}

	if _, err := downloadAndExtractZipWithClient(context.Background(), srv.Client(), srv.URL+"/ok.zip", strings.Repeat("0", 64), filepath.Join(t.TempDir(), "bad"), maxArchiveBytes, true); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected SHA-256 mismatch, got %v", err)
	}
	if _, err := downloadAndExtractZipWithClient(context.Background(), srv.Client(), srv.URL+"/redir-http", validSum, filepath.Join(t.TempDir(), "redir"), maxArchiveBytes, true); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("expected non-HTTPS redirect rejection, got %v", err)
	}
}

func TestScanAllIndexesPATHAndPATHEXT(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PATHEXT precedence test runs on Windows")
	}
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	exe1 := filepath.Join(dir1, "faketool.exe")
	cmd1 := filepath.Join(dir1, "faketool.cmd")
	exe2 := filepath.Join(dir2, "faketool.exe")
	_ = os.WriteFile(exe1, []byte("MZ"), 0o755)
	_ = os.WriteFile(cmd1, []byte("@echo hi"), 0o755)
	_ = os.WriteFile(exe2, []byte("MZ"), 0o755)

	t.Setenv("PATH", dir1+string(os.PathListSeparator)+dir2)
	t.Setenv("PATHEXT", ".EXE;.CMD")

	sc := NewScanner(filepath.Join(t.TempDir(), "runtimes"))
	res := sc.ScanAll([]config.ServiceManifest{
		{ID: "ft", BinaryNames: []string{"faketool"}},
		{ID: "empty", BinaryNames: []string{"doesnotexist-xyz"}},
	})
	if len(res["ft"]) != 1 || !strings.EqualFold(res["ft"][0].Path, exe1) {
		t.Fatalf("expected PATH+PATHEXT to resolve %q, got %+v", exe1, res["ft"])
	}
	if len(res["empty"]) != 0 {
		t.Fatalf("expected no matches for missing binary, got %+v", res["empty"])
	}
}
