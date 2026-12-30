package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/dev0hq/dev0/internal/config"
)

// PathRoute maps a URL path prefix on a virtual host to a loopback upstream target.
type PathRoute struct {
	Prefix      string `json:"prefix"`
	ProxyPort   int    `json:"proxyPort,omitempty"`
	BindAddress string `json:"bindAddress,omitempty"`
	Target      string `json:"target,omitempty"`
	StripPrefix bool   `json:"stripPrefix,omitempty"`
	H2C         bool   `json:"h2c,omitempty"`
}

// Route describes a single local virtual host served by the native proxy.
type Route struct {
	Domain        string      `json:"domain"`
	Aliases       []string    `json:"aliases,omitempty"`
	DocRoot       string      `json:"docRoot,omitempty"`
	Runtime       string      `json:"runtime,omitempty"`
	BindAddress   string      `json:"bindAddress,omitempty"`
	ProxyPort     int         `json:"proxyPort,omitempty"`
	PHPPort       int         `json:"phpPort,omitempty"`
	PHPSocket     string      `json:"phpSocket,omitempty"`
	H2C           bool        `json:"h2c,omitempty"`
	TLSEnabled    bool        `json:"tlsEnabled,omitempty"`
	RedirectHTTPS bool        `json:"redirectHttps,omitempty"`
	CertFile      string      `json:"certFile,omitempty"`
	KeyFile       string      `json:"keyFile,omitempty"`
	PathRoutes    []PathRoute `json:"pathRoutes,omitempty"`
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
		for _, alias := range norm.Aliases {
			if _, exists := byDomain[alias]; exists {
				return fmt.Errorf("route[%d]: duplicate alias %q", i, alias)
			}
		}
		byDomain[norm.Domain] = norm
		for _, alias := range norm.Aliases {
			byDomain[alias] = norm
		}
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
	if len(r.Aliases) > 0 {
		seen := map[string]bool{domain: true}
		cleanAliases := make([]string, 0, len(r.Aliases))
		for _, rawAlias := range r.Aliases {
			trimmed := strings.TrimSpace(rawAlias)
			if trimmed == "" {
				continue
			}
			alias, aErr := NormalizeHost(trimmed)
			if aErr != nil {
				return Route{}, fmt.Errorf("alias %q: %w", rawAlias, aErr)
			}
			if seen[alias] {
				continue
			}
			seen[alias] = true
			cleanAliases = append(cleanAliases, alias)
		}
		r.Aliases = cleanAliases
	}
	r.Runtime = strings.ToLower(strings.TrimSpace(r.Runtime))
	if strings.TrimSpace(r.BindAddress) != "" {
		validBind, bErr := config.ValidateLoopbackBindAddress(r.BindAddress)
		if bErr != nil {
			return Route{}, bErr
		}
		r.BindAddress = validBind
	}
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
	if sock := strings.TrimSpace(r.PHPSocket); sock != "" {
		network, target, isUnix, sErr := ParseFastCGIAddr(sock)
		if sErr != nil {
			return Route{}, fmt.Errorf("invalid phpSocket %q: %w", r.PHPSocket, sErr)
		}
		if !isUnix || network != "unix" {
			return Route{}, fmt.Errorf("invalid phpSocket %q: must be a unix:// or absolute socket path", r.PHPSocket)
		}
		r.PHPSocket = "unix://" + target
	}
	if r.TLSEnabled && (r.CertFile == "" || r.KeyFile == "") {
		return Route{}, errors.New("tls enabled route requires both certFile and keyFile")
	}
	if len(r.PathRoutes) > 0 {
		cleanPRs := make([]PathRoute, 0, len(r.PathRoutes))
		seenPrefix := make(map[string]bool, len(r.PathRoutes))
		for idx, pr := range r.PathRoutes {
			normPR, prErr := normalizePathRoute(pr)
			if prErr != nil {
				return Route{}, fmt.Errorf("pathRoute[%d]: %w", idx, prErr)
			}
			if seenPrefix[normPR.Prefix] {
				return Route{}, fmt.Errorf("pathRoute[%d]: duplicate prefix %q", idx, normPR.Prefix)
			}
			seenPrefix[normPR.Prefix] = true
			cleanPRs = append(cleanPRs, normPR)
		}
		sort.SliceStable(cleanPRs, func(i, j int) bool {
			return len(cleanPRs[i].Prefix) > len(cleanPRs[j].Prefix)
		})
		r.PathRoutes = cleanPRs
	}
	return r, nil
}

func normalizePathRoute(pr PathRoute) (PathRoute, error) {
	rawPrefix := strings.TrimSpace(pr.Prefix)
	if rawPrefix == "" || !strings.HasPrefix(rawPrefix, "/") {
		return PathRoute{}, fmt.Errorf("prefix %q must start with '/'", pr.Prefix)
	}
	for i := 0; i < len(rawPrefix); i++ {
		if rawPrefix[i] < 0x20 || rawPrefix[i] == 0x7f || rawPrefix[i] == '\\' {
			return PathRoute{}, fmt.Errorf("invalid character in prefix %q", pr.Prefix)
		}
	}
	for _, seg := range strings.Split(rawPrefix, "/") {
		if seg == ".." {
			return PathRoute{}, fmt.Errorf("traversal segment not allowed in prefix %q", pr.Prefix)
		}
	}
	pr.Prefix = path.Clean(rawPrefix)

	if strings.TrimSpace(pr.BindAddress) != "" {
		validBind, err := config.ValidateLoopbackBindAddress(pr.BindAddress)
		if err != nil {
			return PathRoute{}, err
		}
		pr.BindAddress = validBind
	}

	if target := strings.TrimSpace(pr.Target); target != "" {
		u, err := url.Parse(target)
		if err != nil {
			return PathRoute{}, fmt.Errorf("invalid target %q: %w", pr.Target, err)
		}
		scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
		if scheme != "http" && scheme != "https" {
			return PathRoute{}, fmt.Errorf("target %q must use http or https scheme", pr.Target)
		}
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			host = "127.0.0.1"
		}
		validHost, err := config.ValidateLoopbackBindAddress(host)
		if err != nil {
			return PathRoute{}, fmt.Errorf("target %q must resolve to loopback: %w", pr.Target, err)
		}
		portStr := u.Port()
		if portStr == "" {
			if scheme == "https" {
				portStr = "443"
			} else {
				portStr = "80"
			}
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return PathRoute{}, fmt.Errorf("invalid target port in %q", pr.Target)
		}
		pr.BindAddress = validHost
		pr.ProxyPort = port
		pr.Target = scheme + "://" + net.JoinHostPort(validHost, strconv.Itoa(port))
		return pr, nil
	}

	if pr.ProxyPort < 1 || pr.ProxyPort > 65535 {
		return PathRoute{}, fmt.Errorf("invalid proxy port %d", pr.ProxyPort)
	}
	return pr, nil
}

// matchPathRoute finds the longest matching PathRoute for reqPath.
func (r Route) matchPathRoute(reqPath string) (PathRoute, bool) {
	if len(r.PathRoutes) == 0 {
		return PathRoute{}, false
	}
	cleanPath := reqPath
	if cleanPath == "" {
		cleanPath = "/"
	}
	for _, pr := range r.PathRoutes {
		if pr.Prefix == "/" || cleanPath == pr.Prefix || strings.HasPrefix(cleanPath, pr.Prefix+"/") {
			return pr, true
		}
	}
	return PathRoute{}, false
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
// It rejects null bytes, backslashes, colons (Windows NTFS ADS), trailing dots/spaces, ".." traversal
// segments, and symlinks resolving outside docRoot.
func ResolveStaticPath(docRoot, urlPath string) (string, error) {
	if docRoot == "" {
		return "", errors.New("empty document root")
	}
	if !utf8.ValidString(urlPath) {
		return "", ErrPathTraversal
	}
	for i := 0; i < len(urlPath); i++ {
		c := urlPath[i]
		if c < 0x20 || c == 0x7f || c == '\\' || c == ':' {
			return "", ErrPathTraversal
		}
	}
	if urlPath == "" {
		urlPath = "/"
	}
	// Reject explicit ".." segments and Windows-normalized trailing dots/spaces before cleaning.
	for _, seg := range strings.Split(urlPath, "/") {
		if seg == ".." {
			return "", ErrPathTraversal
		}
		if seg != "" && seg != "." && (strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ")) {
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
