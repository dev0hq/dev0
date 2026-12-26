package downloader

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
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
