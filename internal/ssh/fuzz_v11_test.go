package ssh

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
)

func FuzzSFTPPathValidate(f *testing.F) {
	f.Add("", "")
	f.Add(".", "/tmp/a")
	f.Add("/", "/")
	f.Add("   /   ", "/var/log/nginx.conf")
	f.Add("../../etc/passwd", "/home/deploy/app")
	f.Add(`foo\..\bar`, `/tmp/dest`)
	f.Add("/var/www/app/.env\x00.txt", "/var/www/app/.env")
	f.Add("/home/deploy/file.txt", "/home/deploy/file2.txt")

	m := NewManager(filepath.Join(f.TempDir(), "known_hosts"), func(string) (store.SSHHost, string, error) {
		return store.SSHHost{}, "", errors.New("fuzz no host")
	})

	f.Fuzz(func(t *testing.T, remotePath, otherPath string) {
		if len(remotePath) > 1024 || len(otherPath) > 1024 {
			return
		}
		_ = hasPathTraversalSegment(remotePath)
		_ = hasPathTraversalSegment(otherPath)

		clean := path.Clean(strings.TrimSpace(remotePath))
		isRootOrEmpty := clean == "" || clean == "." || clean == "/"

		if err := m.SFTPMkdir("fuzz", remotePath); err == nil {
			t.Fatalf("SFTPMkdir unexpectedly succeeded for %q", remotePath)
		}
		if err := m.SFTPDelete("fuzz", remotePath, false); err == nil {
			t.Fatalf("SFTPDelete unexpectedly succeeded for %q", remotePath)
		}
		if err := m.SFTPChmod("fuzz", remotePath, 0o644); err == nil {
			t.Fatalf("SFTPChmod unexpectedly succeeded for %q", remotePath)
		}
		if err := m.SFTPRename("fuzz", remotePath, otherPath); err == nil {
			t.Fatalf("SFTPRename unexpectedly succeeded for %q -> %q", remotePath, otherPath)
		}
		if _, err := m.SFTPReadText("fuzz", remotePath); err == nil {
			t.Fatalf("SFTPReadText unexpectedly succeeded for %q", remotePath)
		}
		if _, err := m.SFTPWriteTextAtomic("fuzz", remotePath, "hello", 0); err == nil {
			t.Fatalf("SFTPWriteTextAtomic unexpectedly succeeded for %q", remotePath)
		}
		if _, err := m.SFTPDownloadToLocalFileWithProgress(context.Background(), "fuzz", remotePath, filepath.Join(t.TempDir(), "dl"), nil); err == nil {
			t.Fatalf("SFTPDownloadToLocalFileWithProgress unexpectedly succeeded for %q", remotePath)
		} else if isRootOrEmpty && !strings.Contains(err.Error(), "invalid remote file path") {
			t.Fatalf("expected invalid remote file path error for %q, got: %v", remotePath, err)
		}
	})
}
