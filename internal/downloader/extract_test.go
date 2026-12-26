package downloader

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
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

	"github.com/ulikunitz/xz"
)

type tarSpec struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}

func makeTarBytes(t *testing.T, specs []tarSpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, s := range specs {
		tf := s.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		mode := s.mode
		if mode == 0 {
			if tf == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     s.name,
			Typeflag: tf,
			Mode:     mode,
			Linkname: s.linkname,
			Size:     int64(len(s.body)),
		}
		if tf != tar.TypeReg && tf != tar.TypeRegA {
			hdr.Size = 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", s.name, err)
		}
		if tf == tar.TypeReg || tf == tar.TypeRegA {
			if _, err := tw.Write([]byte(s.body)); err != nil {
				t.Fatalf("write tar body %s: %v", s.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

func makeTarGzBytes(t *testing.T, specs []tarSpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	if _, err := gzw.Write(makeTarBytes(t, specs)); err != nil {
		t.Fatalf("write gzip payload: %v", err)
	}
	if err := gzw.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func makeTarXzBytes(t *testing.T, specs []tarSpec) []byte {
	t.Helper()
	var buf bytes.Buffer
	xzw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatalf("new xz writer: %v", err)
	}
	if _, err := xzw.Write(makeTarBytes(t, specs)); err != nil {
		t.Fatalf("write xz payload: %v", err)
	}
	if err := xzw.Close(); err != nil {
		t.Fatalf("close xz: %v", err)
	}
	return buf.Bytes()
}

func writeTempFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatalf("write temp %s: %v", name, err)
	}
	return p
}

func TestDetectArchiveFormat(t *testing.T) {
	cases := []struct {
		input, hint, want string
	}{
		{"https://example.com/a.zip", "", FormatZip},
		{"https://example.com/a.tar.gz?token=1", "", FormatTarGz},
		{"https://example.com/a.tgz", "", FormatTarGz},
		{"https://example.com/a.tar.xz", "", FormatTarXz},
		{"https://example.com/a.txz", "", FormatTarXz},
		{"https://example.com/composer.phar", "", FormatBinary},
		{"https://example.com/meilisearch-linux-amd64", "", FormatBinary},
		{"https://example.com/download", "tar.xz", FormatTarXz},
		{"https://example.com/download", ".tgz", FormatTarGz},
	}
	for _, tc := range cases {
		if got := DetectArchiveFormat(tc.input, tc.hint); got != tc.want {
			t.Errorf("DetectArchiveFormat(%q, %q) = %q, want %q", tc.input, tc.hint, got, tc.want)
		}
	}
}

func TestExtractTarGzSafeAndTarXzSafe(t *testing.T) {
	specs := []tarSpec{
		{name: "pkg/", typeflag: tar.TypeDir},
		{name: "pkg/bin/app", body: "#!/bin/sh\necho ok\n", mode: 0o4755}, // setuid must be stripped
		{name: "pkg/README.txt", body: "hello runtime", mode: 0o644},
	}

	// .tar.gz
	gzPath := writeTempFile(t, "ok.tar.gz", makeTarGzBytes(t, specs))
	gzDest := filepath.Join(t.TempDir(), "gz-out")
	if err := ExtractTarGzSafe(gzPath, gzDest); err != nil {
		t.Fatalf("ExtractTarGzSafe: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(gzDest, "pkg", "README.txt")); err != nil || string(b) != "hello runtime" {
		t.Fatalf("tar.gz content mismatch: %q err=%v", string(b), err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(gzDest, "pkg", "bin", "app"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSetuid != 0 {
			t.Fatalf("expected setuid bit stripped, got mode %v", info.Mode())
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("expected executable bit preserved, got mode %v", info.Mode())
		}
	}

	// .tar.xz (pure-Go github.com/ulikunitz/xz)
	xzPath := writeTempFile(t, "ok.tar.xz", makeTarXzBytes(t, specs))
	xzDest := filepath.Join(t.TempDir(), "xz-out")
	if err := ExtractTarXzSafe(xzPath, xzDest); err != nil {
		t.Fatalf("ExtractTarXzSafe: %v", err)
	}
	if b, err := os.ReadFile(filepath.Join(xzDest, "pkg", "bin", "app")); err != nil || !strings.Contains(string(b), "echo ok") {
		t.Fatalf("tar.xz content mismatch: %q err=%v", string(b), err)
	}
}

func TestExtractTarRejectsTraversalSymlinkHardlinkAndSpecialFiles(t *testing.T) {
	badCases := []struct {
		name  string
		spec  tarSpec
		match string
	}{
		{"dotdot", tarSpec{name: "../evil.txt", body: "x"}, "unsafe"},
		{"abs", tarSpec{name: "/etc/passwd", body: "x"}, "unsafe"},
		{"drive", tarSpec{name: `C:\evil.txt`, body: "x"}, "unsafe"},
		{"ads", tarSpec{name: "file.txt:stream", body: "x"}, "unsafe"},
		{"symlink", tarSpec{name: "link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}, "symlink"},
		{"hardlink", tarSpec{name: "hard", typeflag: tar.TypeLink, linkname: "../secret"}, "hardlink"},
		{"fifo", tarSpec{name: "pipe", typeflag: tar.TypeFifo}, "unsafe"},
		{"char", tarSpec{name: "dev", typeflag: tar.TypeChar}, "unsafe"},
	}

	for _, tc := range badCases {
		t.Run("tgz-"+tc.name, func(t *testing.T) {
			p := writeTempFile(t, "bad.tar.gz", makeTarGzBytes(t, []tarSpec{tc.spec}))
			dest := filepath.Join(t.TempDir(), "out")
			err := ExtractTarGzSafe(p, dest)
			if err == nil || !strings.Contains(err.Error(), tc.match) {
				t.Fatalf("expected error containing %q, got %v", tc.match, err)
			}
			if _, statErr := os.Stat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("expected dest untouched on error, statErr=%v", statErr)
			}
		})
		t.Run("txz-"+tc.name, func(t *testing.T) {
			p := writeTempFile(t, "bad.tar.xz", makeTarXzBytes(t, []tarSpec{tc.spec}))
			dest := filepath.Join(t.TempDir(), "out")
			err := ExtractTarXzSafe(p, dest)
			if err == nil || !strings.Contains(err.Error(), tc.match) {
				t.Fatalf("expected error containing %q, got %v", tc.match, err)
			}
		})
	}
}

func TestExtractTarEnforcesDecompressionLimits(t *testing.T) {
	// Entry count limit.
	many := makeTarGzBytes(t, []tarSpec{
		{name: "a.txt", body: "1"},
		{name: "b.txt", body: "2"},
		{name: "c.txt", body: "3"},
	})
	pMany := writeTempFile(t, "many.tar.gz", many)
	if err := extractTarGzSafeWithLimits(pMany, filepath.Join(t.TempDir(), "out"), 2, 1024, 1024); err == nil || !strings.Contains(err.Error(), "too many entries") {
		t.Fatalf("expected entry limit error, got %v", err)
	}

	// Per-file limit (compression bomb style).
	big := makeTarXzBytes(t, []tarSpec{
		{name: "bomb.bin", body: strings.Repeat("0", 4096)},
	})
	pBig := writeTempFile(t, "big.tar.xz", big)
	destBig := filepath.Join(t.TempDir(), "out-big")
	if err := extractTarXzSafeWithLimits(pBig, destBig, 10, 512, 8192); err == nil || !strings.Contains(err.Error(), "max file size") {
		t.Fatalf("expected per-file size limit error, got %v", err)
	}
	if _, err := os.Stat(destBig); !os.IsNotExist(err) {
		t.Fatalf("expected no partial files on bomb rejection, statErr=%v", err)
	}

	// Total uncompressed limit across multiple files.
	total := makeTarGzBytes(t, []tarSpec{
		{name: "a.bin", body: strings.Repeat("a", 600)},
		{name: "b.bin", body: strings.Repeat("b", 600)},
	})
	pTotal := writeTempFile(t, "total.tar.gz", total)
	if err := extractTarGzSafeWithLimits(pTotal, filepath.Join(t.TempDir(), "out-total"), 10, 1024, 1000); err == nil || !strings.Contains(err.Error(), "max total") {
		t.Fatalf("expected total size limit error, got %v", err)
	}
}

func TestInstallBinarySafe(t *testing.T) {
	src := writeTempFile(t, "composer.phar", []byte("#!/usr/bin/env php\n<?php echo 1;\n"))
	dest := filepath.Join(t.TempDir(), "composer")
	if err := InstallBinarySafe(src, dest, "composer.phar"); err != nil {
		t.Fatalf("InstallBinarySafe: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "composer.phar"))
	if err != nil || !strings.Contains(string(got), "<?php") {
		t.Fatalf("unexpected installed binary: %q err=%v", string(got), err)
	}
	for _, bad := range []string{"", "..", "../evil", `a\b`, "bin:stream", "tool.", "tool "} {
		if err := InstallBinarySafe(src, dest, bad); err == nil {
			t.Fatalf("expected bad binary filename %q rejected", bad)
		}
	}
	if err := installBinarySafeWithLimit(src, dest, "big.bin", 4); err == nil || !strings.Contains(err.Error(), "max file size") {
		t.Fatalf("expected binary size cap rejection, got %v", err)
	}
}

func TestDownloadAndInstallRuntimeWithClientAllFormats(t *testing.T) {
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	w, _ := zw.Create("tool.txt")
	_, _ = w.Write([]byte("zip-ok"))
	_ = zw.Close()

	payloads := map[string][]byte{
		"/pkg.zip":          zipBuf.Bytes(),
		"/pkg.tar.gz":       makeTarGzBytes(t, []tarSpec{{name: "tool.txt", body: "tgz-ok"}}),
		"/pkg.tar.xz":       makeTarXzBytes(t, []tarSpec{{name: "tool.txt", body: "txz-ok"}}),
		"/meilisearch-bin":  []byte("bin-ok"),
		"/meilisearch-fail": []byte("tampered"),
	}
	sums := make(map[string]string, len(payloads))
	for k, v := range payloads {
		h := sha256.Sum256(v)
		sums[k] = hex.EncodeToString(h[:])
	}

	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := payloads[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		path, wantFile, wantBody string
	}{
		{"/pkg.zip", "tool.txt", "zip-ok"},
		{"/pkg.tar.gz", "tool.txt", "tgz-ok"},
		{"/pkg.tar.xz", "tool.txt", "txz-ok"},
		{"/meilisearch-bin", "meilisearch-bin", "bin-ok"},
	} {
		dest := filepath.Join(t.TempDir(), "rt")
		sum, err := downloadAndInstallRuntimeWithClient(context.Background(), srv.Client(), srv.URL+tc.path, sums[tc.path], dest, "", maxArchiveBytes, true)
		if err != nil || sum != sums[tc.path] {
			t.Fatalf("%s failed: sum=%q err=%v", tc.path, sum, err)
		}
		data, err := os.ReadFile(filepath.Join(dest, tc.wantFile))
		if err != nil || string(data) != tc.wantBody {
			t.Fatalf("%s extracted %q err=%v, want %q", tc.path, string(data), err, tc.wantBody)
		}
	}

	// Checksum mismatch fails closed before install.
	if _, err := downloadAndInstallRuntimeWithClient(context.Background(), srv.Client(), srv.URL+"/meilisearch-fail", strings.Repeat("0", 64), filepath.Join(t.TempDir(), "bad"), "", maxArchiveBytes, true); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected SHA-256 mismatch error, got %v", err)
	}
}
