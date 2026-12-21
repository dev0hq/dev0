package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"
)

// Route describes a single local virtual host served by the native proxy.
type Route struct {
	Domain     string `json:"domain"`
	DocRoot    string `json:"docRoot,omitempty"`
	Runtime    string `json:"runtime,omitempty"`
	ProxyPort  int    `json:"proxyPort,omitempty"`
	PHPPort    int    `json:"phpPort,omitempty"`
	TLSEnabled bool   `json:"tlsEnabled,omitempty"`
	CertFile   string `json:"certFile,omitempty"`
	KeyFile    string `json:"keyFile,omitempty"`
}

type routeSnapshot struct {
	byDomain map[string]Route
	list     []Route
}

// RouteTable stores virtual host routes with lock-free reads and atomic hot-swap reloads.
type RouteTable struct {
	snap atomic.Pointer[routeSnapshot]
}

// NewRouteTable constructs a validated RouteTable populated with routes.
func NewRouteTable(routes ...Route) (*RouteTable, error) {
	rt := &RouteTable{}
	if err := rt.Replace(routes); err != nil {
		return nil, err
	}
	return rt, nil
}

// Replace atomically swaps the entire routing table after validating every route.
// On error, the previous snapshot remains active untouched.
func (rt *RouteTable) Replace(routes []Route) error {
	byDomain := make(map[string]Route, len(routes))
	list := make([]Route, 0, len(routes))

	for i, r := range routes {
		norm, err := normalizeRoute(r)
		if err != nil {
			return fmt.Errorf("route[%d] (%q): %w", i, r.Domain, err)
		}
		if _, exists := byDomain[norm.Domain]; exists {
			return fmt.Errorf("route[%d]: duplicate domain %q", i, norm.Domain)
		}
		byDomain[norm.Domain] = norm
		list = append(list, norm)
	}

	rt.snap.Store(&routeSnapshot{
		byDomain: byDomain,
		list:     list,
	})
	return nil
}

// Lookup normalizes host and returns its matching Route if present.
func (rt *RouteTable) Lookup(host string) (Route, bool) {
	norm, err := NormalizeHost(host)
	if err != nil {
		return Route{}, false
	}
	return rt.lookupNormalized(norm)
}

func (rt *RouteTable) lookupNormalized(normHost string) (Route, bool) {
	s := rt.snap.Load()
	if s == nil {
		return Route{}, false
	}
	r, ok := s.byDomain[normHost]
	return r, ok
}

// Routes returns a copy of the currently active routes.
func (rt *RouteTable) Routes() []Route {
	s := rt.snap.Load()
	if s == nil {
		return nil
	}
	return slices.Clone(s.list)
}

// Len returns the number of active routes.
func (rt *RouteTable) Len() int {
	s := rt.snap.Load()
	if s == nil {
		return 0
	}
	return len(s.list)
}

func normalizeRoute(r Route) (Route, error) {
	domain, err := NormalizeHost(r.Domain)
	if err != nil {
		return Route{}, err
	}
	r.Domain = domain
	r.Runtime = strings.ToLower(strings.TrimSpace(r.Runtime))
	if r.DocRoot != "" {
		r.DocRoot = filepath.Clean(r.DocRoot)
	}
	r.CertFile = strings.TrimSpace(r.CertFile)
	r.KeyFile = strings.TrimSpace(r.KeyFile)

	if r.ProxyPort < 0 || r.ProxyPort > 65535 {
		return Route{}, fmt.Errorf("invalid proxy port %d", r.ProxyPort)
	}
	if r.PHPPort < 0 || r.PHPPort > 65535 {
		return Route{}, fmt.Errorf("invalid php port %d", r.PHPPort)
	}
	if r.TLSEnabled && (r.CertFile == "" || r.KeyFile == "") {
		return Route{}, errors.New("tls enabled route requires both certFile and keyFile")
	}
	return r, nil
}

// NormalizeHost strictly validates and normalizes an HTTP Host header or SNI server name.
// It strips an optional port, lowercases ASCII characters, trims a single trailing dot,
// and rejects CRLF, control bytes, path/authority characters, and traversal sequences.
func NormalizeHost(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("empty host")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c == 0x7f {
			return "", fmt.Errorf("invalid control or whitespace byte in host")
		}
		switch c {
		case '/', '\\', '?', '#', '@', '%', ',', ';':
			return "", fmt.Errorf("forbidden character %q in host", c)
		}
	}

	host := raw
	if h, port, err := net.SplitHostPort(raw); err == nil {
		if port == "" {
			return "", errors.New("empty port in host")
		}
		portNum, pErr := strconv.Atoi(port)
		if pErr != nil || portNum < 1 || portNum > 65535 {
			return "", errors.New("invalid port in host")
		}
		host = h
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = raw[1 : len(raw)-1]
	} else if strings.Count(raw, ":") == 1 {
		return "", errors.New("invalid host:port syntax")
	}

	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return "", errors.New("empty host")
	}
	if strings.Contains(host, "..") {
		return "", errors.New("invalid traversal sequence in host")
	}

	// Allow valid IP literal hosts (e.g. 127.0.0.1 or ::1).
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", errors.New("ip zone identifiers are not allowed in host")
		}
		return ip.String(), nil
	}

	if len(host) > 253 {
		return "", errors.New("host exceeds maximum length")
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return "", errors.New("invalid host label length")
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("host label cannot start or end with hyphen")
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return "", fmt.Errorf("invalid character %q in host label", c)
		}
	}
	return host, nil
}

// ErrPathTraversal indicates an attempted escape outside a route's document root.
var ErrPathTraversal = errors.New("path escapes document root")

// ResolveStaticPath safely maps a request URL path to a filesystem path confined inside docRoot.
// It rejects null bytes, backslashes, ".." traversal segments, and symlinks resolving outside docRoot.
func ResolveStaticPath(docRoot, urlPath string) (string, error) {
	if docRoot == "" {
		return "", errors.New("empty document root")
	}
	if !utf8.ValidString(urlPath) {
		return "", ErrPathTraversal
	}
	for i := 0; i < len(urlPath); i++ {
		c := urlPath[i]
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "", ErrPathTraversal
		}
	}
	if urlPath == "" {
		urlPath = "/"
	}
	// Reject explicit ".." segments before cleaning so traversal attempts fail closed.
	for _, seg := range strings.Split(urlPath, "/") {
		if seg == ".." {
			return "", ErrPathTraversal
		}
	}

	cleaned := path.Clean("/" + urlPath)
	rel := strings.TrimPrefix(cleaned, "/")

	absRoot, err := filepath.Abs(filepath.Clean(docRoot))
	if err != nil {
		return "", fmt.Errorf("resolve document root: %w", err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("evaluate document root symlinks: %w", err)
	}

	candidate := filepath.Join(realRoot, filepath.FromSlash(rel))
	if !isWithinDir(realRoot, candidate) {
		return "", ErrPathTraversal
	}

	realTarget, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Ensure no existing ancestor symlink escapes docRoot.
			if err := verifyAncestorsWithinRoot(realRoot, filepath.Dir(candidate)); err != nil {
				return "", err
			}
			return candidate, os.ErrNotExist
		}
		return "", err
	}
	if !isWithinDir(realRoot, realTarget) {
		return "", ErrPathTraversal
	}
	return realTarget, nil
}

func verifyAncestorsWithinRoot(realRoot, dir string) error {
	cur := filepath.Clean(dir)
	for isWithinDir(realRoot, cur) {
		realCur, err := filepath.EvalSymlinks(cur)
		if err == nil {
			if !isWithinDir(realRoot, realCur) {
				return ErrPathTraversal
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return nil
}

func isWithinDir(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}
