package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/ssh"
	"github.com/dev0hq/dev0/internal/store"
)

func checkSSHProdConfirm(deps Deps, hostID, action string, confirmProd bool) error {
	if confirmProd || deps.DB == nil {
		return nil
	}
	if h, ok, err := deps.DB.GetSSHHost(hostID); err == nil && ok && db.IsProdEnv(h.Env) {
		return fmt.Errorf("blocked: %s on production host %q requires explicit confirmation", action, h.Label)
	}
	return nil
}

func (api *SSHAPI) SFTPList(hostID, dir string) ([]ssh.SFTPEntry, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return nil, err
	}
	entries, err := mgr.SFTPList(hostID, dir)
	return entries, wrapTOFU(err)
}

func (api *SSHAPI) SFTPReadFile(hostID, path string) (string, error) {
	mgr, _, err := api.m.state()
	if err != nil {
		return "", err
	}
	data, err := mgr.SFTPReadFile(hostID, path)
	return data, wrapTOFU(err)
}

func (api *SSHAPI) SFTPWriteFile(hostID, path, content string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP write", false); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPWriteFile(hostID, path, content))
}

func (api *SSHAPI) SFTPMkdir(hostID, dir string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP mkdir", false); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPMkdir(hostID, dir))
}

func (api *SSHAPI) SFTPRename(hostID, oldPath, newPath string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP rename", false); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPRename(hostID, oldPath, newPath))
}

func (api *SSHAPI) SFTPDelete(hostID, path string, isDir bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP delete", false); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPDelete(hostID, path, isDir))
}

func (api *SSHAPI) SFTPChmod(hostID, path string, mode uint32) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP chmod", false); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPChmod(hostID, path, mode))
}

func (api *SSHAPI) SFTPUploadFile(hostID, localPath, remotePath string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP upload", false); err != nil {
		return err
	}
	cleanLocal, err := validateRegularFilePath("SFTP upload file", localPath)
	if err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPUploadLocalFile(hostID, cleanLocal, remotePath))
}

func (api *SSHAPI) SFTPDownloadFile(hostID, remotePath, localPath string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	if strings.TrimSpace(localPath) == "" || isUNCOrDevicePath(localPath) {
		return fmt.Errorf("invalid download destination path")
	}
	cleanLocal := filepath.Clean(localPath)
	if err := rejectSymlink(filepath.Dir(cleanLocal)); err != nil {
		return err
	}
	if _, lerr := os.Lstat(cleanLocal); lerr == nil {
		if err := rejectSymlink(cleanLocal); err != nil {
			return err
		}
	}
	return wrapTOFU(mgr.SFTPDownloadToLocalFile(hostID, remotePath, cleanLocal))
}

func (api *SSHAPI) ListSnippets() ([]store.Snippet, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	return deps.DB.ListSnippets()
}

func (api *SSHAPI) SaveSnippet(s store.Snippet) (store.Snippet, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return store.Snippet{}, err
	}
	if s.ID == "" {
		ref, err := store.NewSecretRef("snip")
		if err != nil {
			return store.Snippet{}, err
		}
		s.ID = ref
	}
	if err := deps.DB.SaveSnippet(s); err != nil {
		return store.Snippet{}, err
	}
	return s, nil
}

func (api *SSHAPI) DeleteSnippet(id string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	return deps.DB.DeleteSnippet(id)
}

func (api *SSHAPI) StartSSHPTY(sessionID, hostID string, cols, rows int) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	batch := newPTYBatchEmitter(func(chunk string) {
		if deps.EventsEmit != nil {
			deps.EventsEmit("sshpty:data:"+sessionID, chunk)
		}
	})
	err = mgr.StartPTY(
		sessionID,
		hostID,
		cols,
		rows,
		batch.Push,
		func(exitErr error) {
			batch.Close()
			if deps.EventsEmit != nil {
				deps.EventsEmit("sshpty:exit:"+sessionID, map[string]any{"err": errString(exitErr)})
			}
		},
	)
	if err != nil {
		batch.Close()
		var unk *ssh.ErrHostKeyUnknown
		if errors.As(err, &unk) {
			return encodeTOFUError(unk)
		}
		return err
	}
	return nil
}

func (api *SSHAPI) WriteSSHPTY(sessionID, data string) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.WritePTY(sessionID, data)
}

func (api *SSHAPI) ResizeSSHPTY(sessionID string, cols, rows int) error {
	mgr, _, err := api.m.state()
	if err != nil {
		return err
	}
	return mgr.ResizePTY(sessionID, cols, rows)
}

func (api *SSHAPI) CloseSSHPTY(sessionID string) {
	if mgr, _, err := api.m.state(); err == nil {
		mgr.ClosePTY(sessionID)
	}
}
