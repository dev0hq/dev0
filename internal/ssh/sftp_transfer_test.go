package ssh

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/pkg/sftp"
)

func TestTransferProgressWriterReportsLimitsAndCancel(t *testing.T) {
	var buf bytes.Buffer
	var calls []int64
	pw := newTransferProgressWriter(context.Background(), &buf, 100, 50, func(done, _ int64) {
		calls = append(calls, done)
	})
	if n, err := pw.Write(make([]byte, 30)); err != nil || n != 30 {
		t.Fatalf("first write: n=%d err=%v", n, err)
	}
	if _, err := pw.Write(make([]byte, 25)); err == nil {
		t.Fatal("expected maxBytes rejection")
	}

	var buf2 bytes.Buffer
	var gotDone int64
	pw2 := newTransferProgressWriter(context.Background(), &buf2, 100, 1024, func(done, _ int64) {
		gotDone = done
	})
	if _, err := pw2.Write(make([]byte, 100)); err != nil {
		t.Fatalf("exact write: %v", err)
	}
	if gotDone != 100 {
		t.Fatalf("expected final progress callback at 100, got %d", gotDone)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	pw3 := newTransferProgressWriter(ctx, &bytes.Buffer{}, 10, 100, nil)
	if _, err := pw3.Write([]byte("abc")); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestRenameWithRetryOverwritesExistingFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.tmp")
	dst := filepath.Join(dir, "dst.txt")
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := renameWithRetry(src, dst); err != nil {
		t.Fatalf("renameWithRetry: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-content" {
		t.Fatalf("got %q, want new-content", string(got))
	}
}

func newLoopbackSFTPClient(t *testing.T) (*Manager, string) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	srv, err := sftp.NewServer(serverConn)
	if err != nil {
		t.Fatalf("sftp.NewServer: %v", err)
	}
	go func() { _ = srv.Serve() }()
	sc, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		_ = srv.Close()
		t.Fatalf("sftp.NewClientPipe: %v", err)
	}
	t.Cleanup(func() {
		_ = sc.Close()
		_ = srv.Close()
		_ = clientConn.Close()
		_ = serverConn.Close()
	})
	m := NewManager(filepath.Join(t.TempDir(), "known_hosts"), nil)
	const hostID = "sftp-test-host"
	m.clients[hostID] = &clientEntry{sftp: sc}
	return m, hostID
}

func TestSFTPDownloadUploadWithProgressAndSymlink(t *testing.T) {
	m, hostID := newLoopbackSFTPClient(t)
	dir := t.TempDir()
	remoteSrc := filepath.Join(dir, "remote-data.bin")
	payload := bytes.Repeat([]byte("hello-sftp-stream-"), 32<<10) // ~576 KiB
	if err := os.WriteFile(remoteSrc, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "downloaded.bin")

	var mu sync.Mutex
	var ticks []int64
	written, err := m.SFTPDownloadToLocalFileWithProgress(context.Background(), hostID, filepath.ToSlash(remoteSrc), dest, func(done, _ int64) {
		mu.Lock()
		ticks = append(ticks, done)
		mu.Unlock()
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if written != int64(len(payload)) {
		t.Fatalf("written=%d, want %d", written, len(payload))
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("downloaded bytes mismatch")
	}
	mu.Lock()
	if len(ticks) < 2 || ticks[0] != 0 || ticks[len(ticks)-1] != int64(len(payload)) {
		t.Fatalf("unexpected progress ticks: %v", ticks)
	}
	mu.Unlock()

	// Remote symlink download must succeed when symlink points to a regular file.
	if runtime.GOOS != "windows" {
		symPath := filepath.Join(dir, "remote-link.bin")
		if err := os.Symlink(remoteSrc, symPath); err == nil {
			symDest := filepath.Join(dir, "sym-downloaded.bin")
			n, serr := m.SFTPDownloadToLocalFileWithProgress(context.Background(), hostID, filepath.ToSlash(symPath), symDest, nil)
			if serr != nil || n != int64(len(payload)) {
				t.Fatalf("symlink download failed: n=%d err=%v", n, serr)
			}
		}
	}

	// Pre-cancelled context must fail immediately without leaving temp files behind.
	cancelDir := filepath.Join(dir, "cancel-out")
	if err := os.MkdirAll(cancelDir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.SFTPDownloadToLocalFileWithProgress(ctx, hostID, filepath.ToSlash(remoteSrc), filepath.Join(cancelDir, "out.bin"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	entries, err := os.ReadDir(cancelDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no temp files left behind, found %+v", entries)
	}

	// Upload with progress streams exact bytes.
	uploadDest := filepath.Join(dir, "uploaded.bin")
	uWritten, err := m.SFTPUploadLocalFileWithProgress(context.Background(), hostID, dest, filepath.ToSlash(uploadDest), nil)
	if err != nil || uWritten != int64(len(payload)) {
		t.Fatalf("upload: n=%d err=%v", uWritten, err)
	}
}
