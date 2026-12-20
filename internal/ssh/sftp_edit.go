package ssh

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
)

const (
	maxSFTPEditBytes        = 2 << 20 // 2 MiB inline editor cap
	maxMultiHostConcurrency = 6
	maxMultiHostOutputBytes = 64 << 10
)

// SFTPTextFile holds remote text content plus its mtime for conflict detection.
type SFTPTextFile struct {
	Path        string `json:"path"`
	Content     string `json:"content"`
	Size        int64  `json:"size"`
	ModTimeUnix int64  `json:"modTimeUnix"`
}

// MultiHostResult summarizes one host's execution inside a multi-host snippet run.
type MultiHostResult struct {
	HostID     string `json:"hostId"`
	Label      string `json:"label"`
	Output     string `json:"output"`
	ExitCode   int    `json:"exitCode"`
	Error      string `json:"error,omitempty"`
	DurationMs int64  `json:"durationMs"`
}

// SFTPReadText reads a regular non-symlink remote text file up to 2 MiB.
func (m *Manager) SFTPReadText(hostID, remotePath string) (SFTPTextFile, error) {
	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return SFTPTextFile{}, fmt.Errorf("invalid remote file path %q", remotePath)
	}
	var out SFTPTextFile
	err := m.withSFTP(hostID, func(sc *sftp.Client) error {
		info, err := sc.Lstat(cleanRemote)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return fmt.Errorf("remote path %q must be a regular non-symlink file", cleanRemote)
		}
		if info.Size() > maxSFTPEditBytes {
			return fmt.Errorf("file exceeds %d MiB inline editor limit", maxSFTPEditBytes>>20)
		}
		f, err := sc.Open(cleanRemote)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		data, err := io.ReadAll(io.LimitReader(f, maxSFTPEditBytes+1))
		if err != nil {
			return err
		}
		if len(data) > maxSFTPEditBytes {
			return fmt.Errorf("file exceeds %d MiB inline editor limit", maxSFTPEditBytes>>20)
		}
		if bytes.IndexByte(data, 0) >= 0 {
			return fmt.Errorf("file appears to be binary and cannot be opened in the text editor")
		}
		out = SFTPTextFile{
			Path:        cleanRemote,
			Content:     string(data),
			Size:        int64(len(data)),
			ModTimeUnix: info.ModTime().Unix(),
		}
		return nil
	})
	return out, err
}

// SFTPWriteTextAtomic writes content (up to 2 MiB) atomically with optional mtime conflict detection.
func (m *Manager) SFTPWriteTextAtomic(hostID, remotePath, content string, expectedModTime int64) (int64, error) {
	if len(content) > maxSFTPEditBytes {
		return 0, fmt.Errorf("content exceeds %d MiB inline editor limit", maxSFTPEditBytes>>20)
	}
	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return 0, fmt.Errorf("invalid remote file path %q", remotePath)
	}
	var newMtime int64
	err := m.withSFTP(hostID, func(sc *sftp.Client) error {
		if expectedModTime > 0 {
			info, err := sc.Lstat(cleanRemote)
			if err == nil {
				if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
					return fmt.Errorf("remote path %q must be a regular non-symlink file", cleanRemote)
				}
				if info.ModTime().Unix() != expectedModTime {
					return fmt.Errorf("conflict: remote file was modified externally (reload before saving)")
				}
			}
		}
		randBuf := make([]byte, 8)
		if _, err := rand.Read(randBuf); err != nil {
			return fmt.Errorf("generate temp filename: %w", err)
		}
		tmpPath := path.Join(path.Dir(cleanRemote), ".dev0-edit-"+hex.EncodeToString(randBuf))
		f, err := sc.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if err != nil {
			return err
		}
		if _, werr := io.WriteString(f, content); werr != nil {
			_ = f.Close()
			_ = sc.Remove(tmpPath)
			return werr
		}
		if cerr := f.Close(); cerr != nil {
			_ = sc.Remove(tmpPath)
			return cerr
		}
		if err := sc.PosixRename(tmpPath, cleanRemote); err != nil {
			if rerr := sc.Rename(tmpPath, cleanRemote); rerr != nil {
				_ = sc.Remove(tmpPath)
				return rerr
			}
		}
		if st, serr := sc.Lstat(cleanRemote); serr == nil {
			newMtime = st.ModTime().Unix()
		}
		return nil
	})
	return newMtime, err
}

// RunMultiHostSnippet executes command concurrently across hostIDs with bounded concurrency and capped output.
func (m *Manager) RunMultiHostSnippet(hostIDs []string, labels map[string]string, command string) []MultiHostResult {
	results := make([]MultiHostResult, len(hostIDs))
	if len(hostIDs) == 0 {
		return results
	}
	sem := make(chan struct{}, min(maxMultiHostConcurrency, len(hostIDs)))
	var wg sync.WaitGroup
	for i, hid := range hostIDs {
		idx, hostID := i, hid
		lbl := labels[hostID]
		if lbl == "" {
			lbl = hostID
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			start := time.Now()
			res, err := m.RunCommand(hostID, command)
			out := res.Output
			if len(out) > maxMultiHostOutputBytes {
				out = out[:maxMultiHostOutputBytes] + "\n... [truncated]"
			}
			item := MultiHostResult{
				HostID:     hostID,
				Label:      lbl,
				Output:     out,
				ExitCode:   res.ExitCode,
				DurationMs: time.Since(start).Milliseconds(),
			}
			if err != nil {
				item.Error = err.Error()
			}
			results[idx] = item
		}()
	}
	wg.Wait()
	return results
}
