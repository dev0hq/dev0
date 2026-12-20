package nodemgr

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/winproc"
)

const (
	// DefaultComposerPharURL is the official Composer stable PHAR download endpoint.
	DefaultComposerPharURL = "https://getcomposer.org/download/latest-stable/composer.phar"

	maxComposerPharBytes  int64 = 64 << 20 // 64 MiB
	composerDownloadLimit       = 2 * time.Minute
	composerProbeTimeout        = 3 * time.Second
	composerMaxRedirects        = 5
)

var composerVersionRe = regexp.MustCompile(`(?i)composer(?:\s+version)?\s+([0-9]+\.[0-9]+(?:\.[0-9]+)?)`)

// ComposerStatus describes the detected or installed Composer PHAR runtime.
type ComposerStatus struct {
	Installed   bool   `json:"installed"`
	Path        string `json:"path,omitempty"`
	PharPath    string `json:"pharPath,omitempty"`
	Version     string `json:"version,omitempty"`
	Source      string `json:"source,omitempty"` // managed, path, or ""
	SHAVerified bool   `json:"shaVerified,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
}

// ComposerDir returns the managed Composer directory under runtimesDir.
func ComposerDir(runtimesDir string) string {
	return filepath.Join(runtimesDir, "composer")
}

// DetectComposer checks dev0 managed runtimes/composer/ first, then falls back to PATH.
func DetectComposer(runtimesDir string) ComposerStatus {
	if strings.TrimSpace(runtimesDir) != "" {
		dir := ComposerDir(runtimesDir)
		phar := filepath.Join(dir, "composer.phar")
		if info, err := os.Lstat(phar); err == nil && info.Mode().IsRegular() {
			sum, _ := fileSHA256(phar)
			path := phar
			for _, shim := range []string{"composer.bat", "composer.cmd", "composer"} {
				cand := filepath.Join(dir, shim)
				if si, serr := os.Lstat(cand); serr == nil && si.Mode().IsRegular() {
					path = cand
					break
				}
			}
			return ComposerStatus{
				Installed: true,
				Path:      path,
				PharPath:  phar,
				Version:   probeComposerVersion(phar, true),
				Source:    "managed",
				SHA256:    sum,
			}
		}
	}

	for _, name := range composerPathBinaryNames() {
		if p, err := exec.LookPath(name); err == nil {
			clean := filepath.Clean(p)
			isPhar := strings.EqualFold(filepath.Ext(clean), ".phar")
			st := ComposerStatus{
				Installed: true,
				Path:      clean,
				Version:   probeComposerVersion(clean, isPhar),
				Source:    "path",
			}
			if isPhar {
				st.PharPath = clean
				st.SHA256, _ = fileSHA256(clean)
			}
			return st
		}
	}

	return ComposerStatus{}
}

// InstallComposer downloads Composer's PHAR over HTTPS, verifies the mandatory SHA-256 checksum
// (failing closed on missing or mismatched checksums), and commits it atomically into runtimes/composer/.
func InstallComposer(ctx context.Context, runtimesDir, expectedSHA256 string) (ComposerStatus, error) {
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), composerDownloadLimit)
		defer cancel()
	}
	client := newSafeHTTPSClient(composerDownloadLimit)
	return installComposerFromURL(ctx, client, DefaultComposerPharURL, runtimesDir, expectedSHA256, false)
}

func installComposerFromURL(ctx context.Context, client *http.Client, rawURL, runtimesDir, expectedSHA256 string, allowLoopback bool) (ComposerStatus, error) {
	if strings.TrimSpace(runtimesDir) == "" {
		return ComposerStatus{}, errors.New("runtimes directory is required")
	}
	if _, err := validateComposerHTTPSURL(rawURL, allowLoopback); err != nil {
		return ComposerStatus{}, err
	}
	wantSum, err := parseSHA256Hex(expectedSHA256)
	if err != nil {
		return ComposerStatus{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSpace(rawURL), nil)
	if err != nil {
		return ComposerStatus{}, fmt.Errorf("build composer download request: %w", err)
	}

	var c http.Client
	if client != nil {
		c = *client
	}
	prevRedirect := c.CheckRedirect
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= composerMaxRedirects {
			return fmt.Errorf("stopped after %d redirects", composerMaxRedirects)
		}
		if _, err := validateComposerHTTPSURL(r.URL.String(), allowLoopback); err != nil {
			return err
		}
		if prevRedirect != nil {
			return prevRedirect(r, via)
		}
		return nil
	}

	resp, err := c.Do(req)
	if err != nil {
		return ComposerStatus{}, fmt.Errorf("download composer.phar: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ComposerStatus{}, fmt.Errorf("download composer.phar returned HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxComposerPharBytes+1))
	if err != nil {
		return ComposerStatus{}, fmt.Errorf("read composer.phar response: %w", err)
	}
	if int64(len(data)) > maxComposerPharBytes {
		return ComposerStatus{}, fmt.Errorf("composer.phar exceeds maximum allowed size (%d bytes)", maxComposerPharBytes)
	}
	if len(data) == 0 {
		return ComposerStatus{}, errors.New("downloaded composer.phar is empty")
	}

	sumArr := sha256.Sum256(data)
	actualSum := hex.EncodeToString(sumArr[:])
	if subtle.ConstantTimeCompare([]byte(actualSum), []byte(wantSum)) != 1 {
		return ComposerStatus{}, fmt.Errorf("SHA-256 mismatch: expected %s, got %s", wantSum, actualSum)
	}

	composerDir := ComposerDir(runtimesDir)
	if info, lerr := os.Lstat(composerDir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return ComposerStatus{}, fmt.Errorf("composer directory %s must not be a symlink", composerDir)
		}
		if !info.IsDir() {
			return ComposerStatus{}, fmt.Errorf("composer path %s is not a directory", composerDir)
		}
	} else if os.IsNotExist(lerr) {
		if err := os.MkdirAll(composerDir, 0o755); err != nil {
			return ComposerStatus{}, fmt.Errorf("create composer directory: %w", err)
		}
	} else {
		return ComposerStatus{}, fmt.Errorf("stat composer directory: %w", lerr)
	}

	pharPath := filepath.Join(composerDir, "composer.phar")
	if info, lerr := os.Lstat(pharPath); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		return ComposerStatus{}, fmt.Errorf("composer.phar target %s must not be a symlink", pharPath)
	}
	if err := writeFileAtomic(composerDir, "composer-*.tmp", pharPath, data, 0o644); err != nil {
		return ComposerStatus{}, fmt.Errorf("commit composer.phar: %w", err)
	}
	_ = writeComposerShim(composerDir)

	path := pharPath
	if shim := filepath.Join(composerDir, "composer.bat"); fileIsRegular(shim) {
		path = shim
	}
	return ComposerStatus{
		Installed:   true,
		Path:        path,
		PharPath:    pharPath,
		Version:     probeComposerVersion(pharPath, true),
		Source:      "managed",
		SHAVerified: true,
		SHA256:      actualSum,
	}, nil
}

func parseSHA256Hex(raw string) (string, error) {
	sum := strings.TrimSpace(strings.ToLower(raw))
	if sum == "" {
		return "", errors.New("expectedSHA256 is required")
	}
	if len(sum) != 64 {
		return "", errors.New("expectedSHA256 must be a valid 64-character hex string")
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

func validateComposerHTTPSURL(rawURL string, allowLoopback bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid composer URL %q: %w", rawURL, err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, fmt.Errorf("composer download URL must use https: %q", rawURL)
	}
	if u.User != nil {
		return nil, errors.New("composer download URL must not contain userinfo")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("composer download URL is missing host: %q", rawURL)
	}
	if !allowLoopback {
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return nil, fmt.Errorf("composer download URL host %q is not allowed", host)
		}
		if ip := net.ParseIP(host); ip != nil && isDisallowedIP(ip) {
			return nil, fmt.Errorf("composer download URL IP %q is not allowed", host)
		}
	}
	return u, nil
}

func newSafeHTTPSClient(timeout time.Duration) *http.Client {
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
		for _, ipAddr := range ips {
			if isDisallowedIP(ipAddr.IP) {
				return nil, fmt.Errorf("refusing connection to disallowed IP %s for host %s", ipAddr.IP, host)
			}
		}
		var lastErr error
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
	}
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, maxComposerPharBytes+1)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fileIsRegular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func probeComposerVersion(target string, isPhar bool) string {
	ctx, cancel := context.WithTimeout(context.Background(), composerProbeTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if isPhar {
		phpExe, err := exec.LookPath("php")
		if err != nil {
			return ""
		}
		cmd = exec.CommandContext(ctx, phpExe, target, "--version", "--no-ansi")
	} else {
		cmd = exec.CommandContext(ctx, target, "--version", "--no-ansi")
	}
	winproc.ConfigureHiddenWindow(cmd)
	out := winproc.NewCappedBuffer(4096)
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		return ""
	}
	if m := composerVersionRe.FindStringSubmatch(out.String()); len(m) == 2 {
		return m[1]
	}
	return ""
}
