package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestExtractInProcessFlag(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantIn  bool
		wantOut []string
	}{
		{
			name:    "empty",
			args:    nil,
			wantIn:  false,
			wantOut: []string{},
		},
		{
			name:    "no flag",
			args:    []string{"--cli", "status", "--json"},
			wantIn:  false,
			wantOut: []string{"--cli", "status", "--json"},
		},
		{
			name:    "leading flag",
			args:    []string{"--in-process", "--cli", "status"},
			wantIn:  true,
			wantOut: []string{"--cli", "status"},
		},
		{
			name:    "middle and duplicate flag",
			args:    []string{"--cli", "--in-process", "doctor", "--in-process"},
			wantIn:  true,
			wantOut: []string{"--cli", "doctor"},
		},
		{
			name:    "prefix lookalike untouched",
			args:    []string{"--in-process=true"},
			wantIn:  false,
			wantOut: []string{"--in-process=true"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotIn, gotOut := extractInProcessFlag(tc.args)
			if gotIn != tc.wantIn {
				t.Fatalf("extractInProcessFlag(%v) inProcess = %v, want %v", tc.args, gotIn, tc.wantIn)
			}
			if !reflect.DeepEqual(gotOut, tc.wantOut) {
				t.Fatalf("extractInProcessFlag(%v) rest = %v, want %v", tc.args, gotOut, tc.wantOut)
			}
		})
	}
}

func TestSecurityHeadersMiddleware(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("ok"))
	})

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18080/", nil)
	rec := httptest.NewRecorder()
	securityHeadersMiddleware(next).ServeHTTP(rec, req)

	if !called {
		t.Fatal("next handler was not invoked")
	}
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusTeapot)
	}
	if got := rec.Header().Get("Content-Security-Policy"); got != appCSP {
		t.Fatalf("CSP header = %q, want %q", got, appCSP)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want %q", got, "nosniff")
	}
	if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want %q", got, "no-referrer")
	}
}

func TestIsWithinDir(t *testing.T) {
	baseDir := t.TempDir()
	outsideDir := t.TempDir()

	insideFile := filepath.Join(baseDir, "hosts-sync-1.json")
	if err := os.WriteFile(insideFile, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write inside file: %v", err)
	}
	subDir := filepath.Join(baseDir, "sub")
	if err := os.Mkdir(subDir, 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	nestedFile := filepath.Join(subDir, "nested.json")
	if err := os.WriteFile(nestedFile, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write nested file: %v", err)
	}
	outsideFile := filepath.Join(outsideDir, "escape.json")
	if err := os.WriteFile(outsideFile, []byte(`{}`), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}

	got, ok := isWithinDir(baseDir, insideFile)
	if !ok {
		t.Fatalf("expected inside file %q to be allowed", insideFile)
	}
	if got == "" {
		t.Fatal("expected non-empty canonical path")
	}

	if _, ok := isWithinDir(baseDir, nestedFile); !ok {
		t.Fatalf("expected nested regular file %q to be allowed", nestedFile)
	}
	if _, ok := isWithinDir(baseDir, subDir); ok {
		t.Fatalf("expected directory %q to be rejected", subDir)
	}
	if _, ok := isWithinDir(baseDir, outsideFile); ok {
		t.Fatalf("expected outside file %q to be rejected", outsideFile)
	}
	if _, ok := isWithinDir(baseDir, filepath.Join(baseDir, "..", filepath.Base(outsideDir), "escape.json")); ok {
		t.Fatal("expected parent traversal path to be rejected")
	}
	if _, ok := isWithinDir(baseDir, filepath.Join(baseDir, "missing.json")); ok {
		t.Fatal("expected non-existent file to be rejected")
	}

	// Symlink escape check (skip if OS/account forbids creating symlinks).
	linkPath := filepath.Join(baseDir, "link-escape.json")
	if err := os.Symlink(outsideFile, linkPath); err == nil {
		if _, ok := isWithinDir(baseDir, linkPath); ok {
			t.Fatalf("expected symlink %q escaping base dir to be rejected", linkPath)
		}
	}

	// NTFS junction escape check on Windows.
	if runtime.GOOS == "windows" {
		junctionPath := filepath.Join(baseDir, "junction-escape")
		cmd := exec.Command("cmd", "/c", "mklink", "/J", junctionPath, outsideDir)
		if err := cmd.Run(); err != nil {
			t.Skipf("mklink /J unavailable: %v", err)
		}
		t.Cleanup(func() {
			_ = exec.Command("cmd", "/c", "rmdir", junctionPath).Run()
		})
		viaJunction := filepath.Join(junctionPath, "escape.json")
		if _, ok := isWithinDir(baseDir, viaJunction); ok {
			t.Fatalf("expected NTFS junction escape path %q to be rejected", viaJunction)
		}
	}
}

func makeTestTarGz(t *testing.T, files map[string]string, extraType byte, extraName string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if extraName != "" {
		hdr := &tar.Header{Name: extraName, Mode: 0o644, Typeflag: extraType}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLoadEmbeddedAssets(t *testing.T) {
	arch := makeTestTarGz(t, map[string]string{
		"index.html":          "<!doctype html><title>dev0</title>",
		"assets/app-12345.js": "console.log('ok')",
	}, 0, "")
	fsys, err := loadEmbeddedAssets(arch)
	if err != nil {
		t.Fatalf("loadEmbeddedAssets: %v", err)
	}
	got, err := fs.ReadFile(fsys, "index.html")
	if err != nil || string(got) != "<!doctype html><title>dev0</title>" {
		t.Fatalf("unexpected index.html: %q err=%v", got, err)
	}
	entries, err := fs.ReadDir(fsys, "assets")
	if err != nil || len(entries) != 1 || entries[0].Name() != "app-12345.js" {
		t.Fatalf("unexpected assets dir entries: %+v err=%v", entries, err)
	}
	srv := httptest.NewServer(http.FileServer(http.FS(fsys)))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/assets/app-12345.js")
	if err != nil {
		t.Fatalf("http.Get: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for embedded asset, got %d", resp.StatusCode)
	}

	if _, err := loadEmbeddedAssets([]byte("not-gzip")); err == nil {
		t.Fatal("expected error for corrupt gzip")
	}
	badPath := makeTestTarGz(t, map[string]string{"../escape.txt": "x"}, 0, "")
	if _, err := loadEmbeddedAssets(badPath); err == nil {
		t.Fatal("expected error for traversal path")
	}
	badType := makeTestTarGz(t, nil, tar.TypeSymlink, "link")
	if _, err := loadEmbeddedAssets(badType); err == nil {
		t.Fatal("expected error for symlink entry")
	}
}
