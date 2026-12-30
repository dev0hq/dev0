package downloader

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/runtimescan"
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
type DetectedBinary = runtimescan.DetectedBinary

// Scanner locates existing runtimes across managed archives, Laragon, Scoop, Chocolatey, and PATH.
type Scanner = runtimescan.Scanner

// NewScanner builds a Scanner rooted at the managed runtimes directory.
func NewScanner(runtimesDir string) *Scanner {
	return runtimescan.NewScanner(runtimesDir)
}
