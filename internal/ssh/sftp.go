package ssh

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

func isSFTPConnectionError(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, sftp.ErrSSHFxConnectionLost) ||
		errors.Is(err, sftp.ErrSSHFxNoConnection) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed)
}

func (m *Manager) getSFTPClient(hostID string) (*clientEntry, *sftp.Client, error) {
	for attempt := 0; attempt < 2; attempt++ {
		entry, err := m.connectEntry(hostID, make(map[string]bool))
		if err != nil {
			return nil, nil, err
		}
		entry.sftpMu.Lock()
		if entry.closed {
			entry.sftpMu.Unlock()
			m.evictClient(hostID, entry)
			continue
		}
		if entry.sftp != nil {
			sc := entry.sftp
			entry.sftpMu.Unlock()
			return entry, sc, nil
		}
		sc, err := sftp.NewClient(entry.client)
		if err != nil {
			entry.sftpMu.Unlock()
			if attempt == 0 {
				m.evictClient(hostID, entry)
				continue
			}
			return nil, nil, err
		}
		if entry.closed {
			entry.sftpMu.Unlock()
			_ = sc.Close()
			if attempt == 0 {
				continue
			}
			return nil, nil, net.ErrClosed
		}
		entry.sftp = sc
		entry.sftpMu.Unlock()
		return entry, sc, nil
	}
	return nil, nil, net.ErrClosed
}

func (m *Manager) withSFTP(hostID string, fn func(*sftp.Client) error) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		entry, sc, err := m.getSFTPClient(hostID)
		if err != nil {
			return err
		}
		err = fn(sc)
		if err == nil {
			return nil
		}
		if !isSFTPConnectionError(err) {
			return err
		}
		entry.resetSFTP(sc)
		lastErr = err
	}
	return lastErr
}

// SFTPList lists files in remoteDir over a cached SFTP client.
func (m *Manager) SFTPList(hostID, remoteDir string) ([]SFTPEntry, error) {
	if strings.TrimSpace(remoteDir) == "" {
		remoteDir = "."
	}
	cleanDir := path.Clean(remoteDir)
	var out []SFTPEntry
	err := m.withSFTP(hostID, func(sc *sftp.Client) error {
		infos, err := sc.ReadDir(cleanDir)
		if err != nil {
			return err
		}
		out = make([]SFTPEntry, 0, len(infos))
		for _, info := range infos {
			out = append(out, SFTPEntry{
				Name:    info.Name(),
				Path:    path.Join(cleanDir, info.Name()),
				IsDir:   info.IsDir(),
				Size:    info.Size(),
				Mode:    info.Mode().String(),
				ModTime: info.ModTime().Format("2006-01-02 15:04"),
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SFTPReadFile reads small config/text files (capped at 512 KB) over a cached SFTP client.
func (m *Manager) SFTPReadFile(hostID, remotePath string) (string, error) {
	cleanPath := path.Clean(remotePath)
	var data []byte
	err := m.withSFTP(hostID, func(sc *sftp.Client) error {
		info, err := sc.Lstat(cleanPath)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("remote path %q is not a regular file", cleanPath)
		}
		f, err := sc.Open(cleanPath)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		var rerr error
		data, rerr = io.ReadAll(io.LimitReader(f, 512*1024))
		return rerr
	})
	return string(data), err
}

// SFTPWriteFile writes text content (capped at 16 MiB) back to a remote file over a cached SFTP client.
func (m *Manager) SFTPWriteFile(hostID, remotePath, content string) error {
	if len(content) > maxSFTPWriteBytes {
		return fmt.Errorf("SFTP write exceeds %d MiB limit", maxSFTPWriteBytes>>20)
	}
	cleanPath := path.Clean(remotePath)
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		randBuf := make([]byte, 8)
		_, _ = rand.Read(randBuf)
		tmpPath := path.Join(path.Dir(cleanPath), ".dev0-tmp-"+hex.EncodeToString(randBuf))
		f, err := sc.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if err != nil {
			if isSFTPConnectionError(err) {
				return err
			}
			direct, derr := sc.Create(cleanPath)
			if derr != nil {
				if isSFTPConnectionError(derr) {
					return derr
				}
				return err
			}
			_, werr := io.WriteString(direct, content)
			cerr := direct.Close()
			if werr != nil {
				return werr
			}
			return cerr
		}
		_, werr := io.WriteString(f, content)
		cerr := f.Close()
		if werr != nil {
			_ = sc.Remove(tmpPath)
			return werr
		}
		if cerr != nil {
			_ = sc.Remove(tmpPath)
			return cerr
		}
		if err := sc.PosixRename(tmpPath, cleanPath); err != nil {
			if rerr := sc.Rename(tmpPath, cleanPath); rerr != nil {
				_ = sc.Remove(tmpPath)
				return rerr
			}
		}
		return nil
	})
}
