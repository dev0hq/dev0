package downloader

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ulikunitz/xz"
)

// Supported runtime artifact format identifiers.
const (
	FormatZip    = "zip"
	FormatTarGz  = "tar.gz"
	FormatTarXz  = "tar.xz"
	FormatBinary = "binary"
)

// DownloadAndExtractZip downloads url, verifies the mandatory SHA-256 checksum,
// and extracts safely into destDir with zip-slip protection.
func DownloadAndExtractZip(url, expectedSHA256, destDir string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultDownloadTimeout)
	defer cancel()
	return DownloadAndExtractZipContext(ctx, url, expectedSHA256, destDir)
}

// DownloadAndExtractZipContext downloads url with ctx cancellation/timeout, verifies the mandatory
// SHA-256 checksum, and extracts safely into destDir.
func DownloadAndExtractZipContext(ctx context.Context, url, expectedSHA256, destDir string) (string, error) {
	return downloadAndExtractZipWithLimit(ctx, url, expectedSHA256, destDir, maxArchiveBytes)
}

// DownloadAndInstallRuntimeContext downloads a SHA-256 verified runtime artifact (.zip, .tar.gz/.tgz,
// .tar.xz/.txz, or single executable binary) and installs it safely into destDir.
// When format is empty, it is inferred from rawURL's path extension.
func DownloadAndInstallRuntimeContext(ctx context.Context, rawURL, expectedSHA256, destDir, format string) (string, error) {
	return downloadAndInstallRuntimeWithClient(ctx, newSafeHTTPClient(0), rawURL, expectedSHA256, destDir, format, maxArchiveBytes, false)
}

// DetectArchiveFormat normalizes an explicit format hint or infers the archive format from a URL or path.
func DetectArchiveFormat(rawURLOrPath, hint string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(hint), ".")) {
	case "zip":
		return FormatZip
	case "tar.gz", "tgz", "targz":
		return FormatTarGz
	case "tar.xz", "txz", "tarxz":
		return FormatTarXz
	case "binary", "bin", "raw", "exe", "phar":
		return FormatBinary
	}
	target := strings.TrimSpace(rawURLOrPath)
	if u, err := url.Parse(target); err == nil && u.Path != "" {
		target = u.Path
	}
	lower := strings.ToLower(target)
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return FormatTarGz
	case strings.HasSuffix(lower, ".tar.xz"), strings.HasSuffix(lower, ".txz"):
		return FormatTarXz
	case strings.HasSuffix(lower, ".zip"):
		return FormatZip
	default:
		return FormatBinary
	}
}

func artifactBaseName(rawURL string) string {
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Path != "" {
		return path.Base(u.Path)
	}
	return filepath.Base(rawURL)
}

func downloadAndExtractZipWithLimit(ctx context.Context, rawURL, expectedSHA256, destDir string, limitBytes int64) (string, error) {
	if _, err := validateHTTPSURL(rawURL, false); err != nil {
		return "", err
	}
	client := newSafeHTTPClient(0)
	return downloadAndExtractZipWithClient(ctx, client, rawURL, expectedSHA256, destDir, limitBytes, false)
}

func downloadAndExtractZipWithClient(ctx context.Context, client *http.Client, rawURL, expectedSHA256, destDir string, limitBytes int64, allowLoopback bool) (string, error) {
	return downloadAndInstallRuntimeWithClient(ctx, client, rawURL, expectedSHA256, destDir, FormatZip, limitBytes, allowLoopback)
}

func downloadAndInstallRuntimeWithClient(ctx context.Context, client *http.Client, rawURL, expectedSHA256, destDir, format string, limitBytes int64, allowLoopback bool) (string, error) {
	if _, err := validateHTTPSURL(rawURL, allowLoopback); err != nil {
		return "", err
	}
	wantSum, err := parseSHA256Hex(expectedSHA256)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return "", fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	var c http.Client
	if client != nil {
		c = *client
	}
	prevRedirect := c.CheckRedirect
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		if _, err := validateHTTPSURL(r.URL.String(), allowLoopback); err != nil {
			return err
		}
		if prevRedirect != nil {
			return prevRedirect(r, via)
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", rawURL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s returned HTTP %d", rawURL, resp.StatusCode)
	}

	resolvedFormat := DetectArchiveFormat(rawURL, format)
	tmpSuffix := ".bin"
	switch resolvedFormat {
	case FormatZip:
		tmpSuffix = ".zip"
	case FormatTarGz:
		tmpSuffix = ".tar.gz"
	case FormatTarXz:
		tmpSuffix = ".tar.xz"
	}
	tmp, err := os.CreateTemp("", "dev0-runtime-*"+tmpSuffix)
	if err != nil {
		return "", fmt.Errorf("create temp archive: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hasher), io.LimitReader(resp.Body, limitBytes+1))
	if err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close archive: %w", err)
	}
	if written > limitBytes {
		return "", fmt.Errorf("archive exceeds maximum allowed size (%d bytes)", limitBytes)
	}

	actualSum := hex.EncodeToString(hasher.Sum(nil))
	if actualSum != wantSum {
		return "", fmt.Errorf("SHA-256 mismatch: expected %s, got %s", wantSum, actualSum)
	}

	switch resolvedFormat {
	case FormatZip:
		err = ExtractZipSafe(tmpPath, destDir)
	case FormatTarGz:
		err = ExtractTarGzSafe(tmpPath, destDir)
	case FormatTarXz:
		err = ExtractTarXzSafe(tmpPath, destDir)
	case FormatBinary:
		err = InstallBinarySafe(tmpPath, destDir, artifactBaseName(rawURL))
	default:
		err = fmt.Errorf("unsupported runtime artifact format %q", resolvedFormat)
	}
	if err != nil {
		return "", err
	}
	return actualSum, nil
}

// ExtractArchiveSafe extracts a .zip, .tar.gz/.tgz, or .tar.xz/.txz archive safely into destDir.
func ExtractArchiveSafe(archivePath, destDir, format string) error {
	switch DetectArchiveFormat(archivePath, format) {
	case FormatZip:
		return ExtractZipSafe(archivePath, destDir)
	case FormatTarGz:
		return ExtractTarGzSafe(archivePath, destDir)
	case FormatTarXz:
		return ExtractTarXzSafe(archivePath, destDir)
	case FormatBinary:
		return InstallBinarySafe(archivePath, destDir, filepath.Base(archivePath))
	default:
		return fmt.Errorf("unsupported archive format %q", format)
	}
}

// ExtractZipSafe extracts a zip archive while rejecting path-traversal (zip-slip) entries
// and enforcing entry-count and uncompressed size limits via a sibling staging directory.
func ExtractZipSafe(zipPath, destDir string) error {
	return extractZipSafeWithLimits(zipPath, destDir, maxZipEntries, maxZipFileBytes, maxZipTotalBytes)
}

func extractZipSafeWithLimits(zipPath, destDir string, maxEntries int, maxFileBytes, maxTotalBytes int64) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open zip %s: %w", zipPath, err)
	}
	closedZR := false
	defer func() {
		if !closedZR {
			_ = zr.Close()
		}
	}()

	if len(zr.File) > maxEntries {
		return fmt.Errorf("zip contains too many entries (%d > %d)", len(zr.File), maxEntries)
	}

	absDest, stageDir, realStageRoot, cleanup, err := prepareExtractStage(destDir)
	if err != nil {
		return err
	}
	defer cleanup()

	cleanStageRoot := filepath.Clean(stageDir)
	cleanStage := cleanStageRoot + string(os.PathSeparator)
	var totalWritten int64
	for _, f := range zr.File {
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe zip entry symlink: %q", f.Name)
		}
		if f.Mode()&(os.ModeDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeCharDevice) != 0 {
			return fmt.Errorf("unsafe zip entry special file: %q", f.Name)
		}
		relName, err := validateZipEntryName(f.Name)
		if err != nil {
			return err
		}
		if relName == "" {
			continue
		}
		target := filepath.Join(cleanStageRoot, filepath.FromSlash(relName))
		cleanTarget := filepath.Clean(target)
		if !strings.HasPrefix(cleanTarget+string(os.PathSeparator), cleanStage) && cleanTarget != cleanStageRoot {
			return fmt.Errorf("unsafe zip entry path: %q", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", cleanTarget, err)
			}
			if err := ensureContainedNoSymlink(realStageRoot, cleanTarget); err != nil {
				return fmt.Errorf("unsafe zip entry path %q: %w", f.Name, err)
			}
			continue
		}
		if f.UncompressedSize64 > uint64(maxFileBytes) {
			return fmt.Errorf("zip entry %q exceeds max file size (%d bytes)", f.Name, maxFileBytes)
		}
		targetParent := filepath.Dir(cleanTarget)
		if err := os.MkdirAll(targetParent, 0o755); err != nil {
			return fmt.Errorf("mkdir parent %s: %w", cleanTarget, err)
		}
		if err := ensureContainedNoSymlink(realStageRoot, targetParent); err != nil {
			return fmt.Errorf("unsafe zip entry parent %q: %w", f.Name, err)
		}
		if info, lerr := os.Lstat(cleanTarget); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe zip entry symlink target: %q", f.Name)
		}
		in, err := f.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %s: %w", f.Name, err)
		}
		written, copyErr := writeCappedFile(cleanTarget, in, zipEntryMode(relName), maxFileBytes, maxTotalBytes-totalWritten, "zip", f.Name)
		_ = in.Close()
		if copyErr != nil {
			return copyErr
		}
		totalWritten += written
	}

	closedZR = true
	if err := zr.Close(); err != nil {
		return fmt.Errorf("close zip %s: %w", zipPath, err)
	}
	return commitExtractStage(stageDir, absDest)
}

// ExtractTarGzSafe extracts a gzip-compressed tar archive (.tar.gz / .tgz) safely into destDir.
func ExtractTarGzSafe(tarGzPath, destDir string) error {
	return extractTarGzSafeWithLimits(tarGzPath, destDir, maxZipEntries, maxZipFileBytes, maxZipTotalBytes)
}

func extractTarGzSafeWithLimits(tarGzPath, destDir string, maxEntries int, maxFileBytes, maxTotalBytes int64) error {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return fmt.Errorf("open tar.gz %s: %w", tarGzPath, err)
	}
	defer func() { _ = f.Close() }()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream %s: %w", tarGzPath, err)
	}
	defer func() { _ = gzr.Close() }()

	return extractTarStreamSafeWithLimits(gzr, destDir, "tar.gz", maxEntries, maxFileBytes, maxTotalBytes)
}

// ExtractTarXzSafe extracts an xz-compressed tar archive (.tar.xz / .txz) safely using pure-Go xz.
func ExtractTarXzSafe(tarXzPath, destDir string) error {
	return extractTarXzSafeWithLimits(tarXzPath, destDir, maxZipEntries, maxZipFileBytes, maxZipTotalBytes)
}

func extractTarXzSafeWithLimits(tarXzPath, destDir string, maxEntries int, maxFileBytes, maxTotalBytes int64) error {
	f, err := os.Open(tarXzPath)
	if err != nil {
		return fmt.Errorf("open tar.xz %s: %w", tarXzPath, err)
	}
	defer func() { _ = f.Close() }()

	xzr, err := xz.NewReader(f)
	if err != nil {
		return fmt.Errorf("open xz stream %s: %w", tarXzPath, err)
	}
	return extractTarStreamSafeWithLimits(xzr, destDir, "tar.xz", maxEntries, maxFileBytes, maxTotalBytes)
}

func extractTarStreamSafeWithLimits(stream io.Reader, destDir, label string, maxEntries int, maxFileBytes, maxTotalBytes int64) error {
	absDest, stageDir, realStageRoot, cleanup, err := prepareExtractStage(destDir)
	if err != nil {
		return err
	}
	defer cleanup()

	// Cap total decompressed stream bytes to guard against sparse/zero-filled decompression bombs
	// (add headroom for tar headers & padding).
	headerAllowance := int64(maxEntries)*1024 + (1 << 20)
	if headerAllowance < 1<<20 {
		headerAllowance = 1 << 20
	}
	capped := io.LimitReader(stream, maxTotalBytes+headerAllowance)
	tr := tar.NewReader(capped)

	cleanStageRoot := filepath.Clean(stageDir)
	cleanStage := cleanStageRoot + string(os.PathSeparator)
	entries := 0
	var totalWritten int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read %s entry: %w", label, err)
		}
		// Ignore PAX metadata headers; tar.Reader applies them automatically.
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName || hdr.Typeflag == tar.TypeGNULongLink {
			continue
		}
		entries++
		if entries > maxEntries {
			return fmt.Errorf("%s contains too many entries (%d > %d)", label, entries, maxEntries)
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			return fmt.Errorf("unsafe %s entry symlink: %q", label, hdr.Name)
		case tar.TypeLink:
			return fmt.Errorf("unsafe %s entry hardlink: %q", label, hdr.Name)
		case tar.TypeDir, tar.TypeReg:
		default:
			return fmt.Errorf("unsafe %s entry type %q: %q", label, string(hdr.Typeflag), hdr.Name)
		}
		relName, err := validateArchiveEntryName(hdr.Name, label)
		if err != nil {
			return err
		}
		if relName == "" {
			continue
		}
		target := filepath.Join(cleanStageRoot, filepath.FromSlash(relName))
		cleanTarget := filepath.Clean(target)
		if !strings.HasPrefix(cleanTarget+string(os.PathSeparator), cleanStage) && cleanTarget != cleanStageRoot {
			return fmt.Errorf("unsafe %s entry path: %q", label, hdr.Name)
		}
		if hdr.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
				return fmt.Errorf("mkdir %s: %w", cleanTarget, err)
			}
			if err := ensureContainedNoSymlink(realStageRoot, cleanTarget); err != nil {
				return fmt.Errorf("unsafe %s entry path %q: %w", label, hdr.Name, err)
			}
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxFileBytes {
			return fmt.Errorf("%s entry %q exceeds max file size (%d bytes)", label, hdr.Name, maxFileBytes)
		}
		targetParent := filepath.Dir(cleanTarget)
		if err := os.MkdirAll(targetParent, 0o755); err != nil {
			return fmt.Errorf("mkdir parent %s: %w", cleanTarget, err)
		}
		if err := ensureContainedNoSymlink(realStageRoot, targetParent); err != nil {
			return fmt.Errorf("unsafe %s entry parent %q: %w", label, hdr.Name, err)
		}
		if info, lerr := os.Lstat(cleanTarget); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unsafe %s entry symlink target: %q", label, hdr.Name)
		}
		mode := safeExtractedFileMode(relName, os.FileMode(hdr.Mode))
		written, copyErr := writeCappedFile(cleanTarget, tr, mode, maxFileBytes, maxTotalBytes-totalWritten, label, hdr.Name)
		if copyErr != nil {
			return copyErr
		}
		totalWritten += written
	}
	return commitExtractStage(stageDir, absDest)
}

// InstallBinarySafe installs a single downloaded binary safely into destDir/fileName via staging.
func InstallBinarySafe(srcPath, destDir, fileName string) error {
	return installBinarySafeWithLimit(srcPath, destDir, fileName, maxZipFileBytes)
}

func installBinarySafeWithLimit(srcPath, destDir, fileName string, maxFileBytes int64) error {
	cleanName, err := validateSingleBinaryName(fileName)
	if err != nil {
		return err
	}
	srcInfo, err := os.Lstat(srcPath)
	if err != nil {
		return fmt.Errorf("stat binary %s: %w", srcPath, err)
	}
	if srcInfo.Mode()&os.ModeSymlink != 0 || !srcInfo.Mode().IsRegular() {
		return fmt.Errorf("binary source %s must be a regular file", srcPath)
	}
	if srcInfo.Size() > maxFileBytes {
		return fmt.Errorf("binary %q exceeds max file size (%d bytes)", cleanName, maxFileBytes)
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return fmt.Errorf("open binary %s: %w", srcPath, err)
	}
	defer func() { _ = in.Close() }()

	absDest, stageDir, _, cleanup, err := prepareExtractStage(destDir)
	if err != nil {
		return err
	}
	defer cleanup()

	mode := os.FileMode(0o755)
	if strings.EqualFold(filepath.Ext(cleanName), ".phar") {
		mode = 0o644
	}
	target := filepath.Join(stageDir, cleanName)
	if _, err := writeCappedFile(target, in, mode, maxFileBytes, maxFileBytes, "binary", cleanName); err != nil {
		return err
	}
	return commitExtractStage(stageDir, absDest)
}
