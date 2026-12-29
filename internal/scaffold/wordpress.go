package scaffold

import (
	"archive/zip"
	"context"
	// #nosec G505 -- WordPress.org downloads API publishes SHA-1 archive checksums.
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
)

func newWPHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = netguard.NewDialContext(15*time.Second, 30*time.Second, false)
	return &http.Client{
		Timeout:   30 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxWPRedirects {
				return fmt.Errorf("stopped after %d redirects", maxWPRedirects)
			}
			if !strings.EqualFold(req.URL.Scheme, "https") {
				return fmt.Errorf("refusing non-HTTPS redirect to %q", req.URL.String())
			}
			if req.URL.User != nil {
				return fmt.Errorf("refusing redirect URL with userinfo")
			}
			return nil
		},
	}
}

func downloadWPArchive(client *http.Client, zipURL, sha1URL string) (string, error) {
	if client == nil {
		client = newWPHTTPClient()
	}
	var expectedSHA1 string
	if sha1URL != "" {
		sReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, sha1URL, nil)
		if err != nil {
			return "", fmt.Errorf("fetch wordpress sha1: %w", err)
		}
		sResp, err := client.Do(sReq)
		if err != nil {
			return "", fmt.Errorf("fetch wordpress sha1: %w", err)
		}
		var raw []byte
		var readErr error
		statusCode := sResp.StatusCode
		func() {
			defer func() { _ = sResp.Body.Close() }()
			if statusCode == http.StatusOK {
				raw, readErr = io.ReadAll(io.LimitReader(sResp.Body, 1024))
				return
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(sResp.Body, 4<<10))
		}()
		if statusCode != http.StatusOK {
			return "", fmt.Errorf("fetch wordpress sha1: HTTP %d", statusCode)
		}
		if readErr != nil {
			return "", fmt.Errorf("read wordpress sha1: %w", readErr)
		}
		fields := strings.Fields(string(raw))
		if len(fields) == 0 || len(fields[0]) != 40 {
			return "", fmt.Errorf("malformed wordpress sha1 checksum")
		}
		cand := strings.ToLower(fields[0])
		if _, derr := hex.DecodeString(cand); derr != nil {
			return "", fmt.Errorf("invalid wordpress sha1 checksum: %w", derr)
		}
		expectedSHA1 = cand
	}

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, zipURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp("", "dev0-wp-*.zip")
	if err != nil {
		return "", err
	}
	tmpZip := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpZip)
		}
	}()
	// #nosec G401 -- WordPress.org downloads API publishes SHA-1 archive checksums.
	hasher := sha1.New()
	n, err := io.Copy(io.MultiWriter(f, hasher), io.LimitReader(resp.Body, maxWPZipBytes+1))
	if err != nil {
		_ = f.Close()
		return "", err
	}
	if n > maxWPZipBytes {
		_ = f.Close()
		return "", fmt.Errorf("wordpress archive exceeds %d MiB limit", maxWPZipBytes>>20)
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if expectedSHA1 != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != expectedSHA1 {
			return "", fmt.Errorf("wordpress archive SHA-1 mismatch: expected %s, got %s", expectedSHA1, actual)
		}
	}
	cleanup = false
	return tmpZip, nil
}

func downloadAndExtractWP(destDir string) error {
	tmpZip, err := downloadWPArchive(newWPHTTPClient(), "https://wordpress.org/latest.zip", "https://wordpress.org/latest.zip.sha1")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmpZip) }()
	return extractWPZip(tmpZip, destDir)
}

func extractWPZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > maxWPFiles {
		return fmt.Errorf("wordpress archive has too many entries (%d > %d)", len(zr.File), maxWPFiles)
	}

	stagingDir, err := os.MkdirTemp(destDir, ".wp-stage-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stagingDir) }()

	cleanStageRoot := filepath.Clean(stagingDir)
	cleanStagePrefix := cleanStageRoot + string(filepath.Separator)
	fileCount := 0
	var totalBytes int64

	for _, zf := range zr.File {
		if !strings.HasPrefix(zf.Name, "wordpress/") {
			continue
		}
		rel := strings.TrimPrefix(zf.Name, "wordpress/")
		if rel == "" {
			continue
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" || strings.Contains(rel, ":") || strings.ContainsRune(rel, '\x00') {
			return fmt.Errorf("unsafe zip entry %q", zf.Name)
		}
		normRel := strings.ReplaceAll(rel, `\`, "/")
		for _, seg := range strings.Split(normRel, "/") {
			if seg == ".." {
				return fmt.Errorf("unsafe zip entry %q", zf.Name)
			}
		}
		target := filepath.Join(stagingDir, filepath.FromSlash(normRel))
		cleanTarget := filepath.Clean(target)
		if cleanTarget != cleanStageRoot && !strings.HasPrefix(cleanTarget, cleanStagePrefix) {
			return fmt.Errorf("unsafe zip entry %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(cleanTarget, 0o755); err != nil {
				return err
			}
			continue
		}
		fileCount++
		if fileCount > maxWPFiles {
			return fmt.Errorf("wordpress archive exceeds %d file limit", maxWPFiles)
		}
		if zf.UncompressedSize64 > maxWPFileBytes {
			return fmt.Errorf("zip entry %q exceeds %d MiB limit", zf.Name, maxWPFileBytes>>20)
		}
		if err := os.MkdirAll(filepath.Dir(cleanTarget), 0o755); err != nil {
			return err
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		out, err := os.Create(cleanTarget)
		if err != nil {
			_ = rc.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, maxWPFileBytes+1))
		closeOutErr := out.Close()
		closeRcErr := rc.Close()
		if copyErr != nil {
			return copyErr
		}
		if written > maxWPFileBytes {
			return fmt.Errorf("zip entry %q exceeds %d MiB limit", zf.Name, maxWPFileBytes>>20)
		}
		totalBytes += written
		if totalBytes > maxWPTotalBytes {
			return fmt.Errorf("extracted wordpress archive exceeds %d MiB limit", maxWPTotalBytes>>20)
		}
		if closeOutErr != nil {
			return closeOutErr
		}
		if closeRcErr != nil {
			return closeRcErr
		}
	}

	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		return err
	}
	moved := make([]string, 0, len(entries))
	for _, e := range entries {
		dst := filepath.Join(destDir, e.Name())
		if err := os.Rename(filepath.Join(stagingDir, e.Name()), dst); err != nil {
			for _, m := range moved {
				_ = os.RemoveAll(m)
			}
			return err
		}
		moved = append(moved, dst)
	}
	return nil
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
