package downloader

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func validateSingleBinaryName(name string) (string, error) {
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("unsafe binary filename: %q", name)
	}
	if strings.ContainsRune(name, '\x00') || strings.ContainsAny(name, `/\:`) {
		return "", fmt.Errorf("unsafe binary filename: %q", name)
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || name != strings.TrimSpace(name) {
		return "", fmt.Errorf("unsafe binary filename: %q", name)
	}
	return name, nil
}

func prepareExtractStage(destDir string) (absDest, stageDir, realStageRoot string, cleanup func(), err error) {
	absDest, err = filepath.Abs(destDir)
	if err != nil {
		return "", "", "", nil, fmt.Errorf("resolve destination %s: %w", destDir, err)
	}
	if info, lerr := os.Lstat(absDest); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", "", "", nil, fmt.Errorf("destination %s must not be a symlink", absDest)
		}
		if !info.IsDir() {
			return "", "", "", nil, fmt.Errorf("destination %s is not a directory", absDest)
		}
	} else if !os.IsNotExist(lerr) {
		return "", "", "", nil, fmt.Errorf("lstat destination %s: %w", absDest, lerr)
	}
	parentDir := filepath.Dir(absDest)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return "", "", "", nil, fmt.Errorf("create parent %s: %w", parentDir, err)
	}
	stageDir, err = os.MkdirTemp(parentDir, ".dev0-extract-*")
	if err != nil {
		return "", "", "", nil, fmt.Errorf("create staging dir in %s: %w", parentDir, err)
	}
	cleanStageRoot := filepath.Clean(stageDir)
	realStageRoot = cleanStageRoot
	if resolved, rerr := filepath.EvalSymlinks(cleanStageRoot); rerr == nil {
		realStageRoot = resolved
	}
	return absDest, stageDir, realStageRoot, func() { _ = os.RemoveAll(stageDir) }, nil
}

func commitExtractStage(stageDir, absDest string) error {
	info, statErr := os.Lstat(absDest)
	if os.IsNotExist(statErr) {
		if err := os.Rename(stageDir, absDest); err != nil {
			return fmt.Errorf("commit extracted directory %s: %w", absDest, err)
		}
		return nil
	}
	if statErr != nil {
		return fmt.Errorf("lstat destination %s: %w", absDest, statErr)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("destination %s must not be a symlink", absDest)
	}
	if !info.IsDir() {
		return fmt.Errorf("destination %s is not a directory", absDest)
	}
	return moveStageIntoExisting(stageDir, absDest)
}

func writeCappedFile(dst string, in io.Reader, mode os.FileMode, maxFileBytes, remaining int64, label, entryName string) (int64, error) {
	if remaining < 0 {
		return 0, fmt.Errorf("%s exceeds max total uncompressed size", label)
	}
	entryLimit := maxFileBytes
	if remaining < entryLimit {
		entryLimit = remaining
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return 0, fmt.Errorf("create file %s: %w", dst, err)
	}
	written, copyErr := io.Copy(out, io.LimitReader(in, entryLimit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, fmt.Errorf("extract %s: %w", entryName, copyErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("close %s: %w", dst, closeErr)
	}
	if written > entryLimit {
		if written > maxFileBytes {
			return 0, fmt.Errorf("%s entry %q exceeds max file size (%d bytes)", label, entryName, maxFileBytes)
		}
		return 0, fmt.Errorf("%s exceeds max total uncompressed size", label)
	}
	return written, nil
}

func safeExtractedFileMode(name string, archiveMode os.FileMode) os.FileMode {
	// Strip setuid, setgid, and sticky bits; keep user/group/other exec only when present or known script/bin.
	perm := archiveMode & 0o755
	if perm&0o111 != 0 || zipEntryMode(name) == 0o755 {
		return 0o755
	}
	return 0o644
}

func validateZipEntryName(raw string) (string, error) {
	return validateArchiveEntryName(raw, "zip")
}

func validateArchiveEntryName(raw, label string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsafe %s entry path: %q", label, raw)
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) || filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || strings.Contains(raw, ":") {
		return "", fmt.Errorf("unsafe %s entry path: %q", label, raw)
	}
	norm := strings.ReplaceAll(raw, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe %s entry path: %q", label, raw)
		}
	}
	cleaned := strings.Trim(norm, "/")
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

func ensureContainedNoSymlink(realRoot, target string) error {
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path is a symlink: %s", target)
	}
	realTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(realRoot, realTarget)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("path escapes root: %s", target)
	}
	return nil
}

func zipEntryMode(name string) os.FileMode {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".exe", ".dll", ".bat", ".cmd", ".ps1", ".sh":
		return 0o755
	default:
		return 0o644
	}
}

func moveStageIntoExisting(stageDir, destDir string) error {
	realDestRoot, err := filepath.EvalSymlinks(destDir)
	if err != nil {
		return fmt.Errorf("resolve destination %s: %w", destDir, err)
	}
	var createdFiles []string
	var createdDirs []string
	rollback := func() {
		for _, f := range createdFiles {
			_ = os.Remove(f)
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i])
		}
	}
	err = filepath.WalkDir(stageDir, func(src string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(stageDir, src)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		dst := filepath.Join(destDir, rel)
		if d.IsDir() {
			if info, err := os.Lstat(dst); os.IsNotExist(err) {
				if err := os.MkdirAll(dst, 0o755); err != nil {
					return err
				}
				createdDirs = append(createdDirs, dst)
			} else if err != nil {
				return err
			} else if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("destination %s is a symlink", dst)
			}
			return ensureContainedNoSymlink(realDestRoot, dst)
		}
		parent := filepath.Dir(dst)
		if info, err := os.Lstat(parent); os.IsNotExist(err) {
			if err := os.MkdirAll(parent, 0o755); err != nil {
				return err
			}
			createdDirs = append(createdDirs, parent)
		} else if err != nil {
			return err
		} else if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination parent %s is a symlink", parent)
		}
		if err := ensureContainedNoSymlink(realDestRoot, parent); err != nil {
			return err
		}
		info, existedErr := os.Lstat(dst)
		if existedErr == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination file %s is a symlink", dst)
		}
		// #nosec G122 -- src is inside an isolated temp extraction directory created by dev0.
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		if os.IsNotExist(existedErr) {
			createdFiles = append(createdFiles, dst)
		}
		return nil
	})
	if err != nil {
		rollback()
		return fmt.Errorf("commit extracted files into %s: %w", destDir, err)
	}
	return nil
}
