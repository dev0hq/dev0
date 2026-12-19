package downloader

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/config"
)

const (
	maxArchiveBytes        int64 = 512 << 20 // 512 MiB
	maxZipEntries                = 20000
	maxZipFileBytes        int64 = 256 << 20 // 256 MiB per file
	maxZipTotalBytes       int64 = 1 << 30   // 1 GiB total uncompressed
	defaultDownloadTimeout       = 5 * time.Minute
	maxRedirects                 = 5
)

var serviceIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidateServiceID ensures a runtime service identifier is lowercase alphanumeric with _ or - (max 32 chars).
func ValidateServiceID(id string) error {
	if !serviceIDRe.MatchString(id) {
		return fmt.Errorf("invalid service id %q: must match %s", id, serviceIDRe.String())
	}
	return nil
}

func parseSHA256Hex(raw string) (string, error) {
	sum := strings.TrimSpace(strings.ToLower(raw))
	if len(sum) != 64 {
		return "", fmt.Errorf("expectedSHA256 must be a valid 64-character hex string")
	}
	if _, err := hex.DecodeString(sum); err != nil {
		return "", fmt.Errorf("expectedSHA256 is not valid hex: %w", err)
	}
	return sum, nil
}

func isDisallowedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
		// CGNAT 100.64.0.0/10
		if ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127 {
			return true
		}
	}
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() ||
		ip.IsUnspecified()
}

func validateHTTPSURL(rawURL string, allowLoopback bool, allowedHosts ...string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid download URL %q: %w", rawURL, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("download URL must use https: %q", rawURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("download URL must not contain userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("download URL is missing host: %q", rawURL)
	}
	if !allowLoopback {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return nil, fmt.Errorf("download URL host %q is not allowed", host)
		}
		if ip := net.ParseIP(host); ip != nil && isDisallowedIP(ip) {
			return nil, fmt.Errorf("download URL IP %q is not allowed", host)
		}
	}
	if len(allowedHosts) > 0 {
		ok := false
		for _, allowed := range allowedHosts {
			if host == strings.ToLower(allowed) {
				ok = true
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("download URL host %q is not in allowlist", host)
		}
	}
	return u, nil
}

func newSafeHTTPClient(timeout time.Duration, allowedRedirectHosts ...string) *http.Client {
	dialer := &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if isDisallowedIP(ip) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s", ip)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %s", host)
		}
		var lastErr error
		for _, ipAddr := range ips {
			if isDisallowedIP(ipAddr.IP) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s for host %s", ipAddr.IP, host)
			}
		}
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("dial failed")
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			_, err := validateHTTPSURL(req.URL.String(), false, allowedRedirectHosts...)
			return err
		},
	}
}

// DetectedBinary represents a discovered runtime executable on disk.
type DetectedBinary struct {
	ServiceID string `json:"serviceId"`
	Source    string `json:"source"` // managed, laragon, scoop, choco, path, system
	Path      string `json:"path"`
	Version   string `json:"version"`
}

// Scanner locates existing runtimes across managed archives, Laragon, Scoop, Chocolatey, and PATH.
type Scanner struct {
	runtimesDir string
}

// NewScanner builds a Scanner rooted at the managed runtimes directory.
func NewScanner(runtimesDir string) *Scanner {
	return &Scanner{runtimesDir: runtimesDir}
}

const scanMaxWorkers = 8

type scanEnv struct {
	home     string
	pathBins map[string]string
	pathExts []string
}

func buildScanEnv() scanEnv {
	home, _ := os.UserHomeDir()
	var exts []string
	if runtime.GOOS == "windows" {
		rawExt := os.Getenv("PATHEXT")
		if strings.TrimSpace(rawExt) == "" {
			rawExt = ".COM;.EXE;.BAT;.CMD"
		}
		for _, part := range strings.Split(rawExt, ";") {
			e := strings.ToLower(strings.TrimSpace(part))
			if e == "" {
				continue
			}
			if !strings.HasPrefix(e, ".") {
				e = "." + e
			}
			exts = append(exts, e)
		}
	}
	bins := make(map[string]string, 128)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		dir = strings.TrimSpace(strings.Trim(dir, `"`))
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			key := strings.ToLower(entry.Name())
			if _, exists := bins[key]; !exists {
				bins[key] = filepath.Join(dir, entry.Name())
			}
		}
	}
	return scanEnv{home: home, pathBins: bins, pathExts: exts}
}

func (e scanEnv) lookPath(bin string) (string, bool) {
	if strings.ContainsAny(bin, `/\`) {
		p, err := exec.LookPath(bin)
		return p, err == nil
	}
	lower := strings.ToLower(bin)
	if p, ok := e.pathBins[lower]; ok {
		return p, true
	}
	if runtime.GOOS == "windows" && filepath.Ext(bin) == "" {
		for _, ext := range e.pathExts {
			if p, ok := e.pathBins[lower+ext]; ok {
				return p, true
			}
		}
	}
	return "", false
}

// ScanAll scans every supplied service manifest for installed executables.
func (s *Scanner) ScanAll(manifests []config.ServiceManifest) map[string][]DetectedBinary {
	results := make(map[string][]DetectedBinary, len(manifests))
	if len(manifests) == 0 {
		return results
	}
	env := buildScanEnv()
	lists := make([][]DetectedBinary, len(manifests))
	workers := min(len(manifests), scanMaxWorkers)
	jobs := make(chan int, len(manifests))
	for i := range manifests {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				lists[i] = s.scanManifestWithEnv(manifests[i], env)
			}
		}()
	}
	wg.Wait()
	for i, m := range manifests {
		results[m.ID] = lists[i]
	}
	return results
}

// ScanManifest finds installed candidates for one service manifest, deduplicated and ordered by preference.
func (s *Scanner) ScanManifest(m config.ServiceManifest) []DetectedBinary {
	return s.scanManifestWithEnv(m, buildScanEnv())
}

func (s *Scanner) scanManifestWithEnv(m config.ServiceManifest, env scanEnv) []DetectedBinary {
	seen := make(map[string]struct{})
	out := make([]DetectedBinary, 0, 4)

	add := func(source, p string) {
		clean := filepath.Clean(p)
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			return
		}
		if info, err := os.Stat(clean); err != nil || info.IsDir() {
			return
		}
		seen[key] = struct{}{}
		out = append(out, DetectedBinary{
			ServiceID: m.ID,
			Source:    source,
			Path:      clean,
			Version:   guessVersionFromPath(clean, m.Version),
		})
	}

	// 1. Managed runtimes under %AppData%\dev0\runtimes\<id>\**
	managedDir := filepath.Join(s.runtimesDir, m.ID)
	if entries, err := os.ReadDir(managedDir); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				for _, bin := range m.BinaryNames {
					if strings.EqualFold(entry.Name(), bin) {
						add("managed", filepath.Join(managedDir, entry.Name()))
					}
				}
				continue
			}
			for _, bin := range m.BinaryNames {
				add("managed", filepath.Join(managedDir, entry.Name(), bin))
				add("managed", filepath.Join(managedDir, entry.Name(), "bin", bin))
			}
		}
	}

	// 2. Explicit detect globs (Laragon, Program Files, etc.)
	for _, pattern := range m.DetectGlobs {
		if matches, err := filepath.Glob(pattern); err == nil {
			sort.Strings(matches)
			for _, match := range matches {
				add(classifySource(match), match)
			}
		}
	}

	// 3. Scoop & Chocolatey standard locations
	for _, bin := range m.BinaryNames {
		if env.home != "" {
			add("scoop", filepath.Join(env.home, "scoop", "shims", bin))
		}
		add("choco", filepath.Join(`C:\ProgramData\chocolatey\bin`, bin))
	}

	// 4. PATH lookup (pre-indexed once per ScanAll)
	for _, bin := range m.BinaryNames {
		if p, ok := env.lookPath(bin); ok {
			add(classifySource(p), p)
		}
	}

	return out
}

func classifySource(p string) string {
	lower := strings.ToLower(p)
	switch {
	case strings.Contains(lower, "laragon"):
		return "laragon"
	case strings.Contains(lower, "scoop"):
		return "scoop"
	case strings.Contains(lower, "chocolatey"):
		return "choco"
	case strings.Contains(lower, "dev0\\runtimes"):
		return "managed"
	case strings.Contains(lower, "program files"):
		return "system"
	default:
		return "path"
	}
}

func guessVersionFromPath(p, fallback string) string {
	parts := strings.Split(filepath.ToSlash(p), "/")
	for _, part := range parts {
		for _, ch := range part {
			if ch >= '0' && ch <= '9' && strings.Contains(part, ".") {
				return part
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "detected"
}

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

func downloadAndExtractZipWithLimit(ctx context.Context, rawURL, expectedSHA256, destDir string, limitBytes int64) (string, error) {
	if _, err := validateHTTPSURL(rawURL, false); err != nil {
		return "", err
	}
	client := newSafeHTTPClient(0)
	return downloadAndExtractZipWithClient(ctx, client, rawURL, expectedSHA256, destDir, limitBytes, false)
}

func downloadAndExtractZipWithClient(ctx context.Context, client *http.Client, rawURL, expectedSHA256, destDir string, limitBytes int64, allowLoopback bool) (string, error) {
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

	tmp, err := os.CreateTemp("", "dev0-runtime-*.zip")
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

	if err := ExtractZipSafe(tmpPath, destDir); err != nil {
		return "", err
	}
	return actualSum, nil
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

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("resolve destination %s: %w", destDir, err)
	}
	if info, lerr := os.Lstat(absDest); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("destination %s must not be a symlink", absDest)
		}
		if !info.IsDir() {
			return fmt.Errorf("destination %s is not a directory", absDest)
		}
	} else if !os.IsNotExist(lerr) {
		return fmt.Errorf("lstat destination %s: %w", absDest, lerr)
	}
	parentDir := filepath.Dir(absDest)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return fmt.Errorf("create parent %s: %w", parentDir, err)
	}
	stageDir, err := os.MkdirTemp(parentDir, ".dev0-extract-*")
	if err != nil {
		return fmt.Errorf("create staging dir in %s: %w", parentDir, err)
	}
	defer func() { _ = os.RemoveAll(stageDir) }()

	cleanStageRoot := filepath.Clean(stageDir)
	cleanStage := cleanStageRoot + string(os.PathSeparator)
	realStageRoot := cleanStageRoot
	if resolved, rerr := filepath.EvalSymlinks(cleanStageRoot); rerr == nil {
		realStageRoot = resolved
	}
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
		out, err := os.OpenFile(cleanTarget, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, zipEntryMode(relName))
		if err != nil {
			_ = in.Close()
			return fmt.Errorf("create file %s: %w", cleanTarget, err)
		}
		remaining := maxTotalBytes - totalWritten
		if remaining < 0 {
			_ = out.Close()
			_ = in.Close()
			return fmt.Errorf("zip exceeds max total uncompressed size (%d bytes)", maxTotalBytes)
		}
		entryLimit := maxFileBytes
		if remaining < entryLimit {
			entryLimit = remaining
		}
		written, copyErr := io.Copy(out, io.LimitReader(in, entryLimit+1))
		closeOutErr := out.Close()
		_ = in.Close()
		if copyErr != nil {
			return fmt.Errorf("extract %s: %w", f.Name, copyErr)
		}
		if closeOutErr != nil {
			return fmt.Errorf("close %s: %w", cleanTarget, closeOutErr)
		}
		if written > entryLimit {
			if written > maxFileBytes {
				return fmt.Errorf("zip entry %q exceeds max file size (%d bytes)", f.Name, maxFileBytes)
			}
			return fmt.Errorf("zip exceeds max total uncompressed size (%d bytes)", maxTotalBytes)
		}
		totalWritten += written
	}

	closedZR = true
	if err := zr.Close(); err != nil {
		return fmt.Errorf("close zip %s: %w", zipPath, err)
	}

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

func validateZipEntryName(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", fmt.Errorf("unsafe zip entry path: %q", raw)
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) || filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" || strings.Contains(raw, ":") {
		return "", fmt.Errorf("unsafe zip entry path: %q", raw)
	}
	norm := strings.ReplaceAll(raw, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe zip entry path: %q", raw)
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
	case ".exe", ".dll", ".bat", ".cmd", ".ps1":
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
