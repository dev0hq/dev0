package ssh

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"
)

// SFTPList lists files in remoteDir over SFTP.
func (m *Manager) SFTPList(hostID, remoteDir string) ([]SFTPEntry, error) {
	client, err := m.Connect(hostID)
	if err != nil {
		return nil, err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return nil, err
	}
	defer func() { _ = sc.Close() }()
	if strings.TrimSpace(remoteDir) == "" {
		remoteDir = "."
	}
	cleanDir := path.Clean(remoteDir)
	infos, err := sc.ReadDir(cleanDir)
	if err != nil {
		return nil, err
	}
	out := make([]SFTPEntry, 0, len(infos))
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
	return out, nil
}

// SFTPReadFile reads small config/text files (capped at 512 KB) over SFTP.
func (m *Manager) SFTPReadFile(hostID, remotePath string) (string, error) {
	client, err := m.Connect(hostID)
	if err != nil {
		return "", err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return "", err
	}
	defer func() { _ = sc.Close() }()
	cleanPath := path.Clean(remotePath)
	info, err := sc.Lstat(cleanPath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("remote path %q is not a regular file", cleanPath)
	}
	f, err := sc.Open(cleanPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 512*1024))
	return string(data), err
}

// SFTPWriteFile writes text content (capped at 16 MiB) back to a remote file over SFTP.
func (m *Manager) SFTPWriteFile(hostID, remotePath, content string) error {
	if len(content) > maxSFTPWriteBytes {
		return fmt.Errorf("SFTP write exceeds %d MiB limit", maxSFTPWriteBytes>>20)
	}
	client, err := m.Connect(hostID)
	if err != nil {
		return err
	}
	sc, err := sftp.NewClient(client)
	if err != nil {
		return err
	}
	defer func() { _ = sc.Close() }()
	cleanPath := path.Clean(remotePath)
	randBuf := make([]byte, 8)
	_, _ = rand.Read(randBuf)
	tmpPath := path.Join(path.Dir(cleanPath), ".dev0-tmp-"+hex.EncodeToString(randBuf))
	f, err := sc.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		direct, derr := sc.Create(cleanPath)
		if derr != nil {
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
}
