package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/fsutil"
	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	defaultReadHeaderTimeout = 10 * time.Second
	defaultIdleTimeout       = 120 * time.Second
	defaultFastCGITimeout    = 60 * time.Second
	defaultMaxTapBodyBytes   = 256 << 10
)

// TapEvent contains captured request/response metadata emitted to an optional TapFunc.
// It uses only standard library types so internal/proxy stays decoupled from internal/app.
type TapEvent struct {
	Method      string
	URL         string
	Host        string
	StatusCode  int
	DurationMs  int64
	ReqHeaders  http.Header
	RespHeaders http.Header
	ReqBody     []byte
	RespBody    []byte
	Truncated   bool
	CapturedAt  time.Time
	RouteDomain string
	Runtime     string
}

// TapFunc receives HTTP traffic metadata observed by Server when enabled.
type TapFunc func(TapEvent)

// ServerConfig configures a loopback-only native reverse proxy & FastCGI server.
type ServerConfig struct {
	HTTPAddr          string
	HTTPSAddr         string
	BindAddress       string
	RedirectHTTPS     bool
	Routes            []Route
	Tap               TapFunc
	MaxTLSCache       int
	ReadHeaderTimeout time.Duration
	IdleTimeout       time.Duration
	FastCGITimeout    time.Duration
	FastCGIKeepAlive  bool
	FastCGIMaxIdle    int
	ForceAttemptHTTP2 bool
	EnableH2C         bool
	UpstreamH2C       bool
	UpstreamCAFile    string
	UpstreamCAPEM     []byte
	MaxTapBodyBytes   int
	ErrorLog          func(format string, args ...any)
}

// Server is a pure-Go HTTP/1.1 + HTTP/2 loopback reverse proxy, static server, and PHP FastCGI client.
type Server struct {
	cfg    ServerConfig
	routes *RouteTable
	sni    *SNIStore
	fcgi   *FCGIClient
	tap    atomic.Pointer[TapFunc]
	tr     *http.Transport
	h2cTr  *http.Transport

	mu          sync.Mutex
	running     bool
	httpLn      net.Listener
	httpsLn     net.Listener
	httpSrv     *http.Server
	httpsSrv    *http.Server
	boundHTTP   string
	boundHTTPS  string
	serveErrGrp sync.WaitGroup
}

// ValidateLoopbackListenAddr validates that addr is a host:port whose host is strictly 127.0.0.1 or ::1.
func ValidateLoopbackListenAddr(addr string) (string, error) {
	host, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return "", fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	validHost, err := config.ValidateLoopbackBindAddress(host)
	if err != nil {
		return "", err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return "", fmt.Errorf("invalid listen port %q", portStr)
	}
	return net.JoinHostPort(validHost, strconv.Itoa(port)), nil
}

// NewServer validates cfg and constructs an idle Server ready for Start.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.HTTPAddr == "" && cfg.HTTPSAddr == "" {
		return nil, errors.New("at least one of HTTPAddr or HTTPSAddr is required")
	}
	if cfg.HTTPAddr != "" {
		norm, err := ValidateLoopbackListenAddr(cfg.HTTPAddr)
		if err != nil {
			return nil, fmt.Errorf("invalid HTTPAddr: %w", err)
		}
		cfg.HTTPAddr = norm
	}
	if cfg.HTTPSAddr != "" {
		norm, err := ValidateLoopbackListenAddr(cfg.HTTPSAddr)
		if err != nil {
			return nil, fmt.Errorf("invalid HTTPSAddr: %w", err)
		}
		cfg.HTTPSAddr = norm
	}
	if strings.TrimSpace(cfg.BindAddress) != "" {
		normBind, err := config.ValidateLoopbackBindAddress(cfg.BindAddress)
		if err != nil {
			return nil, fmt.Errorf("invalid BindAddress: %w", err)
		}
		cfg.BindAddress = normBind
	} else {
		cfg.BindAddress = "127.0.0.1"
	}
	if cfg.ReadHeaderTimeout <= 0 {
		cfg.ReadHeaderTimeout = defaultReadHeaderTimeout
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = defaultIdleTimeout
	}
	if cfg.FastCGITimeout <= 0 {
		cfg.FastCGITimeout = defaultFastCGITimeout
	}
	if cfg.MaxTapBodyBytes <= 0 {
		cfg.MaxTapBodyBytes = defaultMaxTapBodyBytes
	}

	rt, err := NewRouteTable(cfg.Routes...)
	if err != nil {
		return nil, err
	}

	upstreamTLS, err := buildUpstreamTLSConfig(cfg.UpstreamCAFile, cfg.UpstreamCAPEM)
	if err != nil {
		return nil, err
	}

	h2cProtos := new(http.Protocols)
	h2cProtos.SetHTTP1(false)
	h2cProtos.SetUnencryptedHTTP2(true)

	s := &Server{
		cfg:    cfg,
		routes: rt,
		sni:    NewSNIStore(rt, cfg.MaxTLSCache),
		fcgi:   &FCGIClient{Timeout: cfg.FastCGITimeout, KeepAlive: cfg.FastCGIKeepAlive, MaxIdleConns: cfg.FastCGIMaxIdle},
		tr: &http.Transport{
			Proxy:                 nil,
			DialContext:           netguard.NewDialContext(10*time.Second, 30*time.Second, true),
			TLSClientConfig:       upstreamTLS,
			ForceAttemptHTTP2:     cfg.ForceAttemptHTTP2,
			MaxIdleConns:          128,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		},
		h2cTr: &http.Transport{
			Proxy:                 nil,
			DialContext:           netguard.NewDialContext(10*time.Second, 30*time.Second, true),
			Protocols:             h2cProtos,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 60 * time.Second,
		},
	}
	if cfg.Tap != nil {
		fn := cfg.Tap
		s.tap.Store(&fn)
	}
	return s, nil
}

const maxUpstreamCABytes = 1 << 20 // 1 MiB

func buildUpstreamTLSConfig(caFile string, caPEM []byte) (*tls.Config, error) {
	filePath := strings.TrimSpace(caFile)
	if filePath == "" && len(caPEM) == 0 {
		return nil, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if filePath != "" {
		raw, rerr := fsutil.ReadFileCapped(filePath, maxUpstreamCABytes)
		if rerr != nil {
			return nil, fmt.Errorf("read UpstreamCAFile %q: %w", filePath, rerr)
		}
		if !pool.AppendCertsFromPEM(raw) {
			return nil, fmt.Errorf("UpstreamCAFile %q contains no valid PEM certificates", filePath)
		}
	}
	if len(caPEM) > 0 {
		if len(caPEM) > maxUpstreamCABytes {
			return nil, fmt.Errorf("UpstreamCAPEM exceeds %d MiB limit", maxUpstreamCABytes>>20)
		}
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, errors.New("UpstreamCAPEM contains no valid PEM certificates")
		}
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, nil
}

// SetTap atomically installs or clears the optional HTTP traffic inspector callback.
func (s *Server) SetTap(fn TapFunc) {
	if fn == nil {
		s.tap.Store(nil)
		return
	}
	s.tap.Store(&fn)
}

// Reload atomically replaces the active route table with zero downtime.
func (s *Server) Reload(routes []Route) error {
	return s.routes.Replace(routes)
}

// ErrHTTPSBindFailed is wrapped when the HTTPS listener fails to bind.
var ErrHTTPSBindFailed = errors.New("listen https failed")

// Start binds the configured loopback listener(s) and begins serving HTTP/1.1 + HTTP/2 traffic.
func (s *Server) Start(ctx context.Context) error {
	_, _, err := s.start(ctx, false)
	return err
}

func (s *Server) start(ctx context.Context, allowHTTPFallback bool) (httpOnly bool, fallbackErr error, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.running {
		return false, nil, errors.New("proxy server is already running")
	}

	var lc net.ListenConfig
	var httpLn, httpsLn net.Listener

	if s.cfg.HTTPAddr != "" {
		validAddr, vErr := ValidateLoopbackListenAddr(s.cfg.HTTPAddr)
		if vErr != nil {
			return false, nil, vErr
		}
		httpLn, err = lc.Listen(ctx, "tcp", validAddr)
		if err != nil {
			return false, nil, fmt.Errorf("listen http %s: %w", validAddr, err)
		}
	}
	if s.cfg.HTTPSAddr != "" {
		validAddr, vErr := ValidateLoopbackListenAddr(s.cfg.HTTPSAddr)
		if vErr != nil {
			if httpLn != nil {
				_ = httpLn.Close()
			}
			return false, nil, vErr
		}
		rawLn, lErr := lc.Listen(ctx, "tcp", validAddr)
		if lErr != nil {
			if allowHTTPFallback && httpLn != nil {
				httpOnly = true
				fallbackErr = fmt.Errorf("%w (%s): %w", ErrHTTPSBindFailed, validAddr, lErr)
			} else {
				if httpLn != nil {
					_ = httpLn.Close()
				}
				return false, nil, fmt.Errorf("%w (%s): %w", ErrHTTPSBindFailed, validAddr, lErr)
			}
		} else {
			httpsLn = rawLn
		}
	}

	s.httpLn = httpLn
	s.httpsLn = httpsLn
	s.boundHTTP = ""
	s.boundHTTPS = ""
	if httpLn != nil {
		s.boundHTTP = httpLn.Addr().String()
		var srvProtos *http.Protocols
		if s.cfg.EnableH2C {
			p := new(http.Protocols)
			p.SetHTTP1(true)
			p.SetUnencryptedHTTP2(true)
			srvProtos = p
		}
		s.httpSrv = &http.Server{
			Handler:           s,
			ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
			IdleTimeout:       s.cfg.IdleTimeout,
			Protocols:         srvProtos,
		}
		s.serveErrGrp.Add(1)
		go func(srv *http.Server, ln net.Listener) {
			defer s.serveErrGrp.Done()
			if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				s.logf("http serve error: %v", serveErr)
			}
		}(s.httpSrv, httpLn)
	}
	if httpsLn != nil {
		s.boundHTTPS = httpsLn.Addr().String()
		s.httpsSrv = &http.Server{
			Handler:           s,
			ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
			IdleTimeout:       s.cfg.IdleTimeout,
			TLSConfig:         s.sni.TLSConfig(),
		}
		s.serveErrGrp.Add(1)
		go func(srv *http.Server, ln net.Listener) {
			defer s.serveErrGrp.Done()
			if serveErr := srv.ServeTLS(ln, "", ""); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				s.logf("https serve error: %v", serveErr)
			}
		}(s.httpsSrv, httpsLn)
	}
	s.running = true
	if httpOnly {
		s.logf("https bind failed (%v); continuing in HTTP-only mode on %s", fallbackErr, s.boundHTTP)
	}
	return httpOnly, fallbackErr, nil
}

// Stop gracefully shuts down all active listeners and waits for serving goroutines to exit.
func (s *Server) Stop(ctx context.Context) error {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return nil
	}
	httpSrv := s.httpSrv
	httpsSrv := s.httpsSrv
	s.httpSrv = nil
	s.httpsSrv = nil
	s.httpLn = nil
	s.httpsLn = nil
	s.boundHTTP = ""
	s.boundHTTPS = ""
	s.running = false
	s.mu.Unlock()

	var errs []error
	if httpSrv != nil {
		if err := httpSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	if httpsSrv != nil {
		if err := httpsSrv.Shutdown(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	s.serveErrGrp.Wait()
	s.tr.CloseIdleConnections()
	s.h2cTr.CloseIdleConnections()
	s.fcgi.CloseIdleConnections()
	return errors.Join(errs...)
}

// Running reports whether the server is currently listening.
func (s *Server) Running() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running
}

// FastCGIKeepAlive reports whether FastCGI connection keep-alive pooling is enabled.
func (s *Server) FastCGIKeepAlive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.FastCGIKeepAlive
}

// HTTPAddr returns the bound HTTP listen address (empty when not running or disabled).
func (s *Server) HTTPAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.boundHTTP
}

// HTTPSAddr returns the bound HTTPS listen address (empty when not running or disabled).
func (s *Server) HTTPSAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.boundHTTPS
}

// ServeHTTP dispatches incoming requests strictly by normalized Host header against the atomic RouteTable.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host, err := NormalizeHost(r.Host)
	if err != nil {
		http.Error(w, "bad host header", http.StatusBadRequest)
		return
	}
	route, ok := s.routes.lookupNormalized(host)
	if !ok {
		http.Error(w, "no route configured for host", http.StatusNotFound)
		return
	}

	tapPtr := s.tap.Load()
	if tapPtr == nil {
		s.dispatch(w, r, route)
		return
	}

	start := time.Now()
	reqBody, reqTrunc := peekRequestBody(r, s.cfg.MaxTapBodyBytes)
	reqHeaders := r.Header.Clone()
	rec := &tapResponseWriter{
		ResponseWriter: w,
		status:         http.StatusOK,
		maxBody:        s.cfg.MaxTapBodyBytes,
	}

	s.dispatch(rec, r, route)

	(*tapPtr)(TapEvent{
		Method:      r.Method,
		URL:         r.URL.RequestURI(),
		Host:        r.Host,
		StatusCode:  rec.status,
		DurationMs:  time.Since(start).Milliseconds(),
		ReqHeaders:  reqHeaders,
		RespHeaders: rec.Header().Clone(),
		ReqBody:     reqBody,
		RespBody:    rec.body.Bytes(),
		Truncated:   reqTrunc || rec.truncated,
		CapturedAt:  start.UTC(),
		RouteDomain: route.Domain,
		Runtime:     route.Runtime,
	})
}

func (s *Server) logf(format string, args ...any) {
	if s.cfg.ErrorLog != nil {
		s.cfg.ErrorLog(format, args...)
	}
}
