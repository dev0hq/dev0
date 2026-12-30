package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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

func (api *SSHAPI) SFTPWriteFile(hostID, path, content string, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP write", confirmProd); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPWriteFile(hostID, path, content))
}

func (api *SSHAPI) SFTPMkdir(hostID, dir string, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP mkdir", confirmProd); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPMkdir(hostID, dir))
}

func (api *SSHAPI) SFTPRename(hostID, oldPath, newPath string, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP rename", confirmProd); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPRename(hostID, oldPath, newPath))
}

func (api *SSHAPI) SFTPDelete(hostID, path string, isDir, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP delete", confirmProd); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPDelete(hostID, path, isDir))
}

func (api *SSHAPI) SFTPChmod(hostID, path string, mode uint32, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP chmod", confirmProd); err != nil {
		return err
	}
	return wrapTOFU(mgr.SFTPChmod(hostID, path, mode))
}

func validateDownloadDestPath(localPath string) (string, error) {
	trimmed := strings.TrimSpace(localPath)
	if trimmed == "" || strings.ContainsAny(trimmed, "\x00\r\n") || isUNCOrDevicePath(trimmed) {
		return "", fmt.Errorf("invalid download destination path")
	}
	cleanLocal := filepath.Clean(trimmed)
	base := filepath.Base(cleanLocal)
	if base == "" || base == "." || base == ".." || strings.ContainsAny(base, `:*?"<>|`) {
		return "", fmt.Errorf("invalid download filename %q", base)
	}
	dir := filepath.Dir(cleanLocal)
	// Use os.Stat (not rejectSymlink) so user-selected Windows OneDrive Known Folders,
	// Cloud Files mounts, and NTFS junctions work cleanly.
	dirInfo, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("download destination folder is not accessible: %w", err)
	}
	if !dirInfo.IsDir() {
		return "", fmt.Errorf("download destination parent is not a directory")
	}
	if info, lerr := os.Lstat(cleanLocal); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("refusing to overwrite symlink %q", base)
		}
		if info.IsDir() {
			return "", fmt.Errorf("download destination %q is a directory", base)
		}
	}
	return cleanLocal, nil
}

func emitSFTPProgress(deps Deps, ev ssh.SFTPTransferProgress) {
	Publish(deps.Bus, "ssh:sftp-progress", ev)
	if deps.EventsEmit != nil {
		deps.EventsEmit("ssh:sftp-progress", ev)
	}
}

func makeSFTPProgressEmitter(deps Deps, base ssh.SFTPTransferProgress, start time.Time) func(done, total int64) {
	return func(done, total int64) {
		ev := base
		ev.Status = "running"
		ev.BytesDone = done
		ev.TotalBytes = total
		if total > 0 {
			pct := float64(done) * 100 / float64(total)
			if pct > 100 {
				pct = 100
			}
			ev.Percent = pct
		}
		elapsed := time.Since(start).Seconds()
		if elapsed > 0 && done > 0 {
			ev.BytesPerSecond = int64(float64(done) / elapsed)
		}
		emitSFTPProgress(deps, ev)
	}
}

func (api *SSHAPI) SFTPUploadFile(hostID, localPath, remotePath string) error {
	return api.SFTPUploadFileWithID("", hostID, localPath, remotePath, false)
}

// SFTPUploadFileWithID uploads a local regular file while emitting ssh:sftp-progress events.
func (api *SSHAPI) SFTPUploadFileWithID(transferID, hostID, localPath, remotePath string, confirmProd bool) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if err := checkSSHProdConfirm(deps, hostID, "SFTP upload", confirmProd); err != nil {
		return err
	}
	cleanLocal, err := validateRegularFilePath("SFTP upload file", localPath)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(transferID)
	if id == "" {
		id = fmt.Sprintf("sftp-up-%d", time.Now().UnixNano())
	}
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	api.m.registerSFTPCancel(id, cancel)
	defer api.m.unregisterSFTPCancel(id)

	var totalHint int64
	if info, serr := os.Stat(cleanLocal); serr == nil {
		totalHint = info.Size()
	}
	base := ssh.SFTPTransferProgress{
		TransferID: id,
		HostID:     hostID,
		Direction:  "upload",
		RemotePath: remotePath,
		LocalPath:  cleanLocal,
		FileName:   filepath.Base(cleanLocal),
		TotalBytes: totalHint,
		Status:     "starting",
	}
	start := time.Now()
	emitSFTPProgress(deps, base)

	written, uerr := mgr.SFTPUploadLocalFileWithProgress(ctx, hostID, cleanLocal, remotePath, makeSFTPProgressEmitter(deps, base, start))
	if uerr != nil {
		final := base
		if errors.Is(uerr, context.Canceled) {
			final.Status = "cancelled"
		} else {
			final.Status = "error"
			final.Error = wrapTOFU(uerr).Error()
		}
		emitSFTPProgress(deps, final)
		return wrapTOFU(uerr)
	}
	doneEv := base
	doneEv.Status = "completed"
	doneEv.BytesDone = written
	doneEv.TotalBytes = written
	doneEv.Percent = 100
	if elapsed := time.Since(start).Seconds(); elapsed > 0 && written > 0 {
		doneEv.BytesPerSecond = int64(float64(written) / elapsed)
	}
	emitSFTPProgress(deps, doneEv)
	return nil
}

func (api *SSHAPI) SFTPDownloadFile(hostID, remotePath, localPath string) error {
	return api.SFTPDownloadFileWithID("", hostID, remotePath, localPath)
}

// SFTPDownloadFileWithID downloads a remote file while emitting ssh:sftp-progress events.
func (api *SSHAPI) SFTPDownloadFileWithID(transferID, hostID, remotePath, localPath string) error {
	mgr, deps, err := api.m.state()
	if err != nil {
		return err
	}
	cleanLocal, err := validateDownloadDestPath(localPath)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(transferID)
	if id == "" {
		id = fmt.Sprintf("sftp-dl-%d", time.Now().UnixNano())
	}
	baseCtx := deps.StopCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithCancel(baseCtx)
	api.m.registerSFTPCancel(id, cancel)
	defer api.m.unregisterSFTPCancel(id)

	base := ssh.SFTPTransferProgress{
		TransferID: id,
		HostID:     hostID,
		Direction:  "download",
		RemotePath: remotePath,
		LocalPath:  cleanLocal,
		FileName:   filepath.Base(cleanLocal),
		Status:     "starting",
	}
	start := time.Now()
	emitSFTPProgress(deps, base)

	written, derr := mgr.SFTPDownloadToLocalFileWithProgress(ctx, hostID, remotePath, cleanLocal, makeSFTPProgressEmitter(deps, base, start))
	if derr != nil {
		final := base
		if errors.Is(derr, context.Canceled) {
			final.Status = "cancelled"
		} else {
			final.Status = "error"
			final.Error = wrapTOFU(derr).Error()
		}
		emitSFTPProgress(deps, final)
		return wrapTOFU(derr)
	}
	doneEv := base
	doneEv.Status = "completed"
	doneEv.BytesDone = written
	doneEv.TotalBytes = written
	doneEv.Percent = 100
	if elapsed := time.Since(start).Seconds(); elapsed > 0 && written > 0 {
		doneEv.BytesPerSecond = int64(float64(written) / elapsed)
	}
	emitSFTPProgress(deps, doneEv)
	return nil
}

// CancelSFTPTransfer cancels an in-flight SFTP download or upload by transfer ID.
func (api *SSHAPI) CancelSFTPTransfer(transferID string) bool {
	return api.m.cancelSFTPTransfer(strings.TrimSpace(transferID))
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
