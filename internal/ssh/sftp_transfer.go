package ssh

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

const (
	sftpProgressInterval = 100 * time.Millisecond
	sftpProgressMinBytes = 256 << 10 // 256 KiB
	sftpRenameAttempts   = 4
	sftpRenameBackoff    = 60 * time.Millisecond
)

// SFTPTransferProgress describes real-time progress for an SFTP download or upload.
type SFTPTransferProgress struct {
	TransferID     string  `json:"transferId"`
	HostID         string  `json:"hostId"`
	Direction      string  `json:"direction"` // "download" | "upload"
	RemotePath     string  `json:"remotePath"`
	LocalPath      string  `json:"localPath"`
	FileName       string  `json:"fileName"`
	BytesDone      int64   `json:"bytesDone"`
	TotalBytes     int64   `json:"totalBytes"`
	Percent        float64 `json:"percent"`
	BytesPerSecond int64   `json:"bytesPerSecond"`
	Status         string  `json:"status"` // "starting" | "running" | "completed" | "cancelled" | "error"
	Error          string  `json:"error,omitempty"`
}

type transferProgressWriter struct {
	ctx        context.Context
	w          io.Writer
	written    int64
	total      int64
	maxBytes   int64
	lastEmit   time.Time
	lastBytes  int64
	onProgress func(done, total int64)
}

func newTransferProgressWriter(ctx context.Context, w io.Writer, total, maxBytes int64, onProgress func(done, total int64)) *transferProgressWriter {
	if ctx == nil {
		ctx = context.Background()
	}
	return &transferProgressWriter{
		ctx:        ctx,
		w:          w,
		total:      total,
		maxBytes:   maxBytes,
		lastEmit:   time.Now(),
		onProgress: onProgress,
	}
}

func (pw *transferProgressWriter) Write(p []byte) (int, error) {
	if err := pw.ctx.Err(); err != nil {
		return 0, err
	}
	if pw.maxBytes > 0 && pw.written+int64(len(p)) > pw.maxBytes {
		return 0, fmt.Errorf("transfer exceeds %d GiB limit", pw.maxBytes>>30)
	}
	n, err := pw.w.Write(p)
	if n > 0 {
		pw.written += int64(n)
		if pw.onProgress != nil {
			now := time.Now()
			if now.Sub(pw.lastEmit) >= sftpProgressInterval || pw.written-pw.lastBytes >= sftpProgressMinBytes || (pw.total > 0 && pw.written >= pw.total) {
				pw.lastEmit = now
				pw.lastBytes = pw.written
				pw.onProgress(pw.written, pw.total)
			}
		}
	}
	return n, err
}

func renameWithRetry(src, dst string) error {
	var lastErr error
	for i := 0; i < sftpRenameAttempts; i++ {
		if err := os.Rename(src, dst); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < sftpRenameAttempts-1 {
			time.Sleep(sftpRenameBackoff)
		}
	}
	return lastErr
}

// SFTPUploadLocalFileWithProgress streams a local regular file (capped at 2 GiB) to remotePath
// atomically while reporting progress and honoring ctx cancellation.
func (m *Manager) SFTPUploadLocalFileWithProgress(
	ctx context.Context,
	hostID, localPath, remotePath string,
	onProgress func(done, total int64),
) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		return 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return 0, fmt.Errorf("local upload source must be a regular file")
	}
	if info.Size() > maxSFTPTransferBytes {
		return 0, fmt.Errorf("upload exceeds %d GiB limit", maxSFTPTransferBytes>>30)
	}
	in, err := os.Open(localPath)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()

	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return 0, fmt.Errorf("invalid remote destination path %q", remotePath)
	}

	var totalWritten int64
	err = m.withSFTP(hostID, func(sc *sftp.Client) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if _, serr := in.Seek(0, io.SeekStart); serr != nil {
			return serr
		}
		randBuf := make([]byte, 8)
		if _, rerr := rand.Read(randBuf); rerr != nil {
			return fmt.Errorf("generate temp upload name: %w", rerr)
		}
		tmpPath := path.Join(path.Dir(cleanRemote), ".dev0-up-"+hex.EncodeToString(randBuf))
		out, oerr := sc.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if oerr != nil {
			return oerr
		}
		var closeOutOnce sync.Once
		var clErr error
		closeOut := func() error {
			closeOutOnce.Do(func() { clErr = out.Close() })
			return clErr
		}
		copyDone := make(chan struct{})
		watcherDone := make(chan struct{})
		go func() {
			defer close(watcherDone)
			select {
			case <-ctx.Done():
				_ = closeOut()
			case <-copyDone:
			}
		}()
		if onProgress != nil {
			onProgress(0, info.Size())
		}
		pw := newTransferProgressWriter(ctx, out, info.Size(), maxSFTPTransferBytes, onProgress)
		written, cerr := io.Copy(pw, in)
		close(copyDone)
		<-watcherDone
		_ = closeOut()
		if ctxErr := ctx.Err(); ctxErr != nil {
			_ = sc.Remove(tmpPath)
			return ctxErr
		}
		if cerr != nil {
			_ = sc.Remove(tmpPath)
			return cerr
		}
		if clErr != nil {
			_ = sc.Remove(tmpPath)
			return clErr
		}
		if err := sc.PosixRename(tmpPath, cleanRemote); err != nil {
			if rerr := sc.Rename(tmpPath, cleanRemote); rerr != nil {
				_ = sc.Remove(tmpPath)
				return rerr
			}
		}
		totalWritten = written
		if onProgress != nil {
			total := info.Size()
			if written > total {
				total = written
			}
			onProgress(written, total)
		}
		return nil
	})
	return totalWritten, err
}

// SFTPDownloadToLocalFileWithProgress streams a remote regular file (following symlinks, capped at
// 2 GiB) to localPath atomically while reporting progress and honoring ctx cancellation.
// It intentionally avoids wrapping sftp.File in io.LimitReader so pkg/sftp uses its fast concurrent
// pipelined File.WriteTo path.
func (m *Manager) SFTPDownloadToLocalFileWithProgress(
	ctx context.Context,
	hostID, remotePath, localPath string,
	onProgress func(done, total int64),
) (int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return 0, fmt.Errorf("invalid remote file path %q", remotePath)
	}

	var totalWritten int64
	err := m.withSFTP(hostID, func(sc *sftp.Client) error {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		// Use Stat (not Lstat) so symlinked remote files (e.g. Nginx configs, current/.env) download cleanly.
		info, serr := sc.Stat(cleanRemote)
		if serr != nil {
			return serr
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("remote path %q is not a regular file", cleanRemote)
		}
		if info.Size() > maxSFTPTransferBytes {
			return fmt.Errorf("download exceeds %d GiB limit", maxSFTPTransferBytes>>30)
		}
		in, oerr := sc.Open(cleanRemote)
		if oerr != nil {
			return oerr
		}
		var closeInOnce sync.Once
		closeIn := func() {
			closeInOnce.Do(func() { _ = in.Close() })
		}
		defer closeIn()

		tmp, terr := os.CreateTemp(filepath.Dir(localPath), ".dev0-dl-*.tmp")
		if terr != nil {
			return terr
		}
		tmpName := tmp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpName)
			}
		}()

		copyDone := make(chan struct{})
		watcherDone := make(chan struct{})
		go func() {
			defer close(watcherDone)
			select {
			case <-ctx.Done():
				closeIn()
			case <-copyDone:
			}
		}()
		if onProgress != nil {
			onProgress(0, info.Size())
		}
		pw := newTransferProgressWriter(ctx, tmp, info.Size(), maxSFTPTransferBytes, onProgress)
		written, cerr := io.Copy(pw, in)
		close(copyDone)
		<-watcherDone
		if ctxErr := ctx.Err(); ctxErr != nil {
			_ = tmp.Close()
			return ctxErr
		}
		if cerr != nil {
			_ = tmp.Close()
			return cerr
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := renameWithRetry(tmpName, localPath); err != nil {
			return err
		}
		cleanup = false
		totalWritten = written
		if onProgress != nil {
			total := info.Size()
			if written > total {
				total = written
			}
			onProgress(written, total)
		}
		return nil
	})
	return totalWritten, err
}
