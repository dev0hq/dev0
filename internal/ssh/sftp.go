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
	"path/filepath"
	"strings"

	"github.com/pkg/sftp"
)

const maxSFTPTransferBytes = 256 << 20 // 256 MiB binary transfer cap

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

// SFTPMkdir creates remoteDir (including parents).
func (m *Manager) SFTPMkdir(hostID, remoteDir string) error {
	cleanDir := path.Clean(strings.TrimSpace(remoteDir))
	if cleanDir == "" || cleanDir == "." {
		return fmt.Errorf("directory path is required")
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		return sc.MkdirAll(cleanDir)
	})
}

// SFTPRename renames or moves a remote file or directory.
func (m *Manager) SFTPRename(hostID, oldPath, newPath string) error {
	oldClean := path.Clean(strings.TrimSpace(oldPath))
	newClean := path.Clean(strings.TrimSpace(newPath))
	if oldClean == "" || newClean == "" || oldClean == "/" || newClean == "/" {
		return fmt.Errorf("valid source and destination paths are required")
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		if err := sc.PosixRename(oldClean, newClean); err != nil {
			return sc.Rename(oldClean, newClean)
		}
		return nil
	})
}

// SFTPDelete deletes a remote file or empty directory.
func (m *Manager) SFTPDelete(hostID, remotePath string, isDir bool) error {
	cleanPath := path.Clean(strings.TrimSpace(remotePath))
	if cleanPath == "" || cleanPath == "/" || cleanPath == "." {
		return fmt.Errorf("refusing to delete root or empty path")
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		if isDir {
			return sc.RemoveDirectory(cleanPath)
		}
		return sc.Remove(cleanPath)
	})
}

// SFTPChmod updates POSIX permission bits on a remote path.
func (m *Manager) SFTPChmod(hostID, remotePath string, mode uint32) error {
	cleanPath := path.Clean(strings.TrimSpace(remotePath))
	if cleanPath == "" || cleanPath == "." {
		return fmt.Errorf("remote path is required")
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		return sc.Chmod(cleanPath, os.FileMode(mode&0o7777))
	})
}

// SFTPUploadLocalFile streams a local regular file (capped at 256 MiB) to remotePath atomically.
func (m *Manager) SFTPUploadLocalFile(hostID, localPath, remotePath string) error {
	info, err := os.Lstat(localPath)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("local upload source must be a regular file")
	}
	if info.Size() > maxSFTPTransferBytes {
		return fmt.Errorf("upload exceeds %d MiB limit", maxSFTPTransferBytes>>20)
	}
	in, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return fmt.Errorf("invalid remote destination path %q", remotePath)
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		if _, serr := in.Seek(0, io.SeekStart); serr != nil {
			return serr
		}
		randBuf := make([]byte, 8)
		if _, rerr := rand.Read(randBuf); rerr != nil {
			return fmt.Errorf("generate temp upload name: %w", rerr)
		}
		tmpPath := path.Join(path.Dir(cleanRemote), ".dev0-up-"+hex.EncodeToString(randBuf))
		out, err := sc.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if err != nil {
			return err
		}
		written, cerr := io.Copy(out, io.LimitReader(in, maxSFTPTransferBytes+1))
		clErr := out.Close()
		if cerr != nil {
			_ = sc.Remove(tmpPath)
			return cerr
		}
		if written > maxSFTPTransferBytes {
			_ = sc.Remove(tmpPath)
			return fmt.Errorf("upload exceeds %d MiB limit", maxSFTPTransferBytes>>20)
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
		return nil
	})
}

// SFTPDownloadToLocalFile streams a remote regular file (capped at 256 MiB) to localPath atomically.
func (m *Manager) SFTPDownloadToLocalFile(hostID, remotePath, localPath string) error {
	cleanRemote := path.Clean(strings.TrimSpace(remotePath))
	if cleanRemote == "" || cleanRemote == "." || cleanRemote == "/" {
		return fmt.Errorf("invalid remote file path %q", remotePath)
	}
	return m.withSFTP(hostID, func(sc *sftp.Client) error {
		info, err := sc.Lstat(cleanRemote)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("remote path %q is not a regular file", cleanRemote)
		}
		if info.Size() > maxSFTPTransferBytes {
			return fmt.Errorf("download exceeds %d MiB limit", maxSFTPTransferBytes>>20)
		}
		in, err := sc.Open(cleanRemote)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()

		tmp, err := os.CreateTemp(filepath.Dir(localPath), ".dev0-dl-*.tmp")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpName)
			}
		}()
		written, err := io.Copy(tmp, io.LimitReader(in, maxSFTPTransferBytes+1))
		if err != nil {
			_ = tmp.Close()
			return err
		}
		if written > maxSFTPTransferBytes {
			_ = tmp.Close()
			return fmt.Errorf("download exceeds %d MiB limit", maxSFTPTransferBytes>>20)
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := os.Rename(tmpName, localPath); err != nil {
			return err
		}
		cleanup = false
		return nil
	})
}
