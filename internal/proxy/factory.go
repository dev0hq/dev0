package proxy

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
)

// ResolveAddrs normalizes the configured loopback bind address and resolves the HTTP/HTTPS
// listen addresses shared by both --in-process mode and dev0d ProxyOwner mode.
func ResolveAddrs(cfg config.Config) (bindAddr, httpAddr, httpsAddr string) {
	bindAddr = strings.TrimSpace(cfg.BindAddress)
	if bindAddr == "" {
		bindAddr = "127.0.0.1"
	}
	if valid, err := config.ValidateLoopbackBindAddress(bindAddr); err == nil {
		bindAddr = valid
	} else {
		bindAddr = "127.0.0.1"
	}
	httpPort := cfg.Proxy.HTTPPort
	if httpPort <= 0 {
		httpPort = 80
	}
	httpsPort := cfg.Proxy.HTTPSPort
	if httpsPort <= 0 {
		httpsPort = 443
	}
	httpAddr = net.JoinHostPort(bindAddr, strconv.Itoa(httpPort))
	httpsAddr = net.JoinHostPort(bindAddr, strconv.Itoa(httpsPort))
	return bindAddr, httpAddr, httpsAddr
}

// ServerConfigFromConfig builds a ServerConfig from cfg so --in-process and dev0d run
// identical proxy settings (including FastCGIKeepAlive, HTTP/2, HTTPS redirect, and loopback-only binding).
func ServerConfigFromConfig(cfg config.Config, routes []Route, tap TapFunc, errorLog func(format string, args ...any)) ServerConfig {
	return ServerConfigFromConfigWithPaths(cfg, config.Paths{}, routes, tap, errorLog)
}

// ServerConfigFromConfigWithPaths builds a ServerConfig from cfg and paths, wiring the local
// dev0 Root CA (dev0-root-ca.crt) as UpstreamCAFile when present inside paths.CertsDir.
func ServerConfigFromConfigWithPaths(cfg config.Config, paths config.Paths, routes []Route, tap TapFunc, errorLog func(format string, args ...any)) ServerConfig {
	bindAddr, httpAddr, httpsAddr := ResolveAddrs(cfg)
	upstreamCAFile := ""
	if strings.TrimSpace(paths.CertsDir) != "" {
		cand := filepath.Join(paths.CertsDir, "dev0-root-ca.crt")
		if info, err := os.Stat(cand); err == nil && info.Mode().IsRegular() {
			upstreamCAFile = cand
		}
	}
	return ServerConfig{
		HTTPAddr:          httpAddr,
		HTTPSAddr:         httpsAddr,
		BindAddress:       bindAddr,
		RedirectHTTPS:     cfg.Proxy.HTTPSPort > 0,
		Routes:            routes,
		Tap:               tap,
		FastCGIKeepAlive:  cfg.Proxy.FastCGIKeepAlive,
		FastCGIMaxIdle:    DefaultFastCGIMaxIdleConns,
		ForceAttemptHTTP2: true,
		UpstreamCAFile:    upstreamCAFile,
		ErrorLog:          errorLog,
	}
}

// NewServerFromConfig validates cfg and constructs an idle Server via the shared config factory.
func NewServerFromConfig(cfg config.Config, routes []Route, tap TapFunc, errorLog func(format string, args ...any)) (*Server, error) {
	return NewServer(ServerConfigFromConfig(cfg, routes, tap, errorLog))
}

// NewServerFromConfigWithPaths validates cfg + paths and constructs an idle Server with local CA trust.
func NewServerFromConfigWithPaths(cfg config.Config, paths config.Paths, routes []Route, tap TapFunc, errorLog func(format string, args ...any)) (*Server, error) {
	return NewServer(ServerConfigFromConfigWithPaths(cfg, paths, routes, tap, errorLog))
}

// ParseListenPort extracts the TCP port from a bound host:port string, or returns 0.
func ParseListenPort(addr string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return 0
	}
	return port
}

// StartWithHTTPFallback starts both configured HTTP and HTTPS listeners. If both are
// configured and only HTTPS binding fails, it keeps the already-bound HTTP listener serving
// instead of aborting startup and returns httpOnly=true plus the underlying HTTPS bind error.
func (s *Server) StartWithHTTPFallback(ctx context.Context) (httpOnly bool, fallbackErr error, err error) {
	return s.start(ctx, true)
}
