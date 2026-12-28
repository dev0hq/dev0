package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSanitizeDownloadFilename(t *testing.T) {
	cases := map[string]string{
		"report:2026*?.csv":  "report_2026__.csv",
		"CON":                "_CON",
		"nul.txt":            "_nul.txt",
		"trailing. . ":       "trailing",
		"/etc/nginx/my.conf": "my.conf",
		"..":                 "download",
		"":                   "download",
	}
	for in, want := range cases {
		if got := sanitizeDownloadFilename(in); got != want {
			t.Errorf("sanitizeDownloadFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateDownloadDestPath(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "backup.sql")
	if got, err := validateDownloadDestPath(good); err != nil || got != filepath.Clean(good) {
		t.Fatalf("expected valid path %q, got %q err=%v", good, got, err)
	}
	subDir := filepath.Join(dir, "subdir")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"",
		`\\server\share\file.txt`,
		filepath.Join(dir, "bad:name.txt"),
		subDir,
		filepath.Join(dir, "missing-dir", "file.txt"),
	} {
		if _, err := validateDownloadDestPath(bad); err == nil {
			t.Errorf("expected rejection for %q", bad)
		}
	}
}

func TestIsDialogCancelled(t *testing.T) {
	if isDialogCancelled(nil) {
		t.Fatal("nil must not be treated as cancelled")
	}
	if !isDialogCancelled(errors.New("cancelled by user")) {
		t.Fatal("expected cancelled by user to match")
	}
	if isDialogCancelled(errors.New("permission denied")) {
		t.Fatal("unrelated error must not be treated as cancelled")
	}
}

func TestSSHModuleCancelSFTPTransferAndClose(t *testing.T) {
	m := NewSSHModule()
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	m.registerSFTPCancel("t1", cancel1)
	m.registerSFTPCancel("t2", cancel2)

	if !m.cancelSFTPTransfer("t1") {
		t.Fatal("expected cancelSFTPTransfer(t1) to return true")
	}
	if ctx1.Err() == nil {
		t.Fatal("expected ctx1 cancelled")
	}
	if m.cancelSFTPTransfer("t1") {
		t.Fatal("expected second cancel of t1 to return false")
	}
	if ctx2.Err() != nil {
		t.Fatal("ctx2 should still be active")
	}
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if ctx2.Err() == nil {
		t.Fatal("expected Close() to cancel active transfer t2")
	}
}
