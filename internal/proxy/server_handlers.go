package proxy

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, route Route) {
	if r.TLS == nil && route.TLSEnabled && (route.RedirectHTTPS || s.cfg.RedirectHTTPS) {
		if targetURL, ok := s.httpsRedirectURL(r); ok {
			code := http.StatusPermanentRedirect
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				code = http.StatusMovedPermanently
			}
			http.Redirect(w, r, targetURL, code)
			return
		}
	}
	if pr, matched := route.matchPathRoute(r.URL.Path); matched {
		s.servePathRoute(w, r, route, pr)
		return
	}
	if route.ProxyPort > 0 {
		s.serveReverseProxy(w, r, route)
		return
	}
	if (route.PHPPort > 0 || route.PHPSocket != "") && (route.Runtime == "php" || looksLikePHPRequest(r.URL.Path)) {
		s.servePHP(w, r, route)
		return
	}
	if route.DocRoot != "" {
		s.serveStatic(w, r, route.DocRoot)
		return
	}
	http.Error(w, "route has no upstream or document root", http.StatusBadGateway)
}

func (s *Server) effectiveBindAddr(routeBind string) string {
	if strings.TrimSpace(routeBind) != "" {
		return routeBind
	}
	if strings.TrimSpace(s.cfg.BindAddress) != "" {
		return s.cfg.BindAddress
	}
	return "127.0.0.1"
}

func (s *Server) httpsRedirectURL(r *http.Request) (string, bool) {
	httpsAddr := s.HTTPSAddr()
	if httpsAddr == "" {
		// Never redirect to a dead HTTPS port while running in HTTP-only fallback mode.
		if s.Running() {
			return "", false
		}
		httpsAddr = s.cfg.HTTPSAddr
	}
	if httpsAddr == "" {
		return "", false
	}
	_, portStr, err := net.SplitHostPort(httpsAddr)
	if err != nil || portStr == "" || portStr == "0" {
		return "", false
	}
	host := stripHostPort(r.Host)
	if host == "" {
		return "", false
	}
	authority := host
	if portStr != "443" {
		authority = net.JoinHostPort(host, portStr)
	}
	return "https://" + authority + r.URL.RequestURI(), true
}

func (s *Server) transportForUpstream(useH2C bool, scheme string) *http.Transport {
	if scheme == "http" && (useH2C || s.cfg.UpstreamH2C) && s.h2cTr != nil {
		return s.h2cTr
	}
	return s.tr
}

func isGRPCWebContentType(ct string) bool {
	lower := strings.ToLower(strings.TrimSpace(ct))
	return strings.HasPrefix(lower, "application/grpc-web")
}

func (s *Server) servePathRoute(w http.ResponseWriter, r *http.Request, route Route, pr PathRoute) {
	scheme := "http"
	bindAddr := s.effectiveBindAddr(pr.BindAddress)
	if pr.BindAddress == "" && route.BindAddress != "" {
		bindAddr = route.BindAddress
	}
	if strings.HasPrefix(pr.Target, "https://") {
		scheme = "https"
	}
	target := &url.URL{
		Scheme: scheme,
		Host:   net.JoinHostPort(bindAddr, strconv.Itoa(pr.ProxyPort)),
	}
	useH2C := pr.H2C || route.H2C
	rp := &httputil.ReverseProxy{
		Transport:     s.transportForUpstream(useH2C, scheme),
		FlushInterval: -1,
		Rewrite: func(prx *httputil.ProxyRequest) {
			prx.SetURL(target)
			if pr.StripPrefix && pr.Prefix != "/" {
				trimmed := strings.TrimPrefix(prx.In.URL.Path, pr.Prefix)
				if trimmed == "" || !strings.HasPrefix(trimmed, "/") {
					trimmed = "/" + trimmed
				}
				prx.Out.URL.Path = trimmed
				prx.Out.URL.RawPath = ""
			}
			prx.Out.Host = prx.In.Host
			prx.SetXForwarded()
			if prx.In.TLS != nil {
				prx.Out.Header.Set("X-Forwarded-Proto", "https")
			} else {
				prx.Out.Header.Set("X-Forwarded-Proto", "http")
			}
			if ip, _, err := net.SplitHostPort(prx.In.RemoteAddr); err == nil {
				prx.Out.Header.Set("X-Real-IP", ip)
			}
			if isGRPCWebContentType(prx.In.Header.Get("Content-Type")) && prx.Out.Header.Get("TE") == "" {
				prx.Out.Header.Set("TE", "trailers")
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
			s.logf("path proxy %s%s -> %s error: %v", route.Domain, pr.Prefix, target.Host, proxyErr)
			http.Error(rw, "bad gateway", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) serveReverseProxy(w http.ResponseWriter, r *http.Request, route Route) {
	bindAddr := s.effectiveBindAddr(route.BindAddress)
	target := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort(bindAddr, strconv.Itoa(route.ProxyPort)),
	}
	rp := &httputil.ReverseProxy{
		Transport:     s.transportForUpstream(route.H2C, target.Scheme),
		FlushInterval: -1, // immediate flushing for SSE/gRPC-Web streaming responses
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			if pr.In.TLS != nil {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			} else {
				pr.Out.Header.Set("X-Forwarded-Proto", "http")
			}
			if ip, _, err := net.SplitHostPort(pr.In.RemoteAddr); err == nil {
				pr.Out.Header.Set("X-Real-IP", ip)
			}
			if isGRPCWebContentType(pr.In.Header.Get("Content-Type")) && pr.Out.Header.Get("TE") == "" {
				pr.Out.Header.Set("TE", "trailers")
			}
		},
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, proxyErr error) {
			s.logf("proxy %s -> %s error: %v", route.Domain, target.Host, proxyErr)
			http.Error(rw, "bad gateway", http.StatusBadGateway)
		},
	}
	rp.ServeHTTP(w, r)
}

func (s *Server) servePHP(w http.ResponseWriter, r *http.Request, route Route) {
	if route.DocRoot == "" {
		http.Error(w, "php route missing document root", http.StatusBadGateway)
		return
	}
	if isBlockedDotPath(r.URL.Path) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Serve non-PHP static assets directly from DocRoot.
	if !looksLikePHPRequest(r.URL.Path) {
		target, err := ResolveStaticPath(route.DocRoot, r.URL.Path)
		if errors.Is(err, ErrPathTraversal) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if err == nil {
			if strings.EqualFold(filepath.Ext(strings.TrimRight(target, ". ")), ".php") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if info, statErr := os.Stat(target); statErr == nil && info.Mode().IsRegular() {
				serveConfinedFile(w, r, target, info)
				return
			}
		}
	}

	scriptFile, scriptName, pathInfo, err := ResolveScriptFilename(route.DocRoot, r.URL.Path)
	if err != nil {
		switch {
		case errors.Is(err, ErrPathTraversal):
			http.Error(w, "forbidden", http.StatusForbidden)
		case errors.Is(err, os.ErrNotExist):
			http.Error(w, "not found", http.StatusNotFound)
		default:
			s.logf("resolve php script %s%s: %v", route.Domain, r.URL.Path, err)
			http.Error(w, "bad gateway", http.StatusBadGateway)
		}
		return
	}

	addr := route.PHPSocket
	if addr == "" {
		addr = net.JoinHostPort(s.effectiveBindAddr(route.BindAddress), strconv.Itoa(route.PHPPort))
	}
	stderr, headersSent, err := s.fcgi.ServeHTTP(w, r, addr, route.DocRoot, scriptFile, scriptName, pathInfo)
	if stderr != "" {
		s.logf("fastcgi stderr (%s): %s", route.Domain, stderr)
	}
	if err != nil {
		s.logf("fastcgi %s -> %s error: %v", route.Domain, addr, err)
		if !headersSent {
			switch {
			case errors.Is(err, ErrPathTraversal):
				http.Error(w, "forbidden", http.StatusForbidden)
			case errors.Is(err, ErrFCGIBodyTooLarge):
				http.Error(w, "request entity too large", http.StatusRequestEntityTooLarge)
			default:
				http.Error(w, "bad gateway", http.StatusBadGateway)
			}
		}
	}
}

func isBlockedDotPath(urlPath string) bool {
	cleaned := path.Clean("/" + urlPath)
	segs := strings.Split(strings.TrimPrefix(cleaned, "/"), "/")
	for i, seg := range segs {
		if seg == "" || seg == "." {
			continue
		}
		if strings.HasPrefix(seg, ".") {
			if i == 0 && strings.EqualFold(seg, ".well-known") {
				continue
			}
			return true
		}
	}
	return false
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, docRoot string) {
	if isBlockedDotPath(r.URL.Path) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	target, err := ResolveStaticPath(docRoot, r.URL.Path)
	if err != nil {
		switch {
		case errors.Is(err, ErrPathTraversal):
			http.Error(w, "forbidden", http.StatusForbidden)
		case errors.Is(err, os.ErrNotExist):
			http.Error(w, "not found", http.StatusNotFound)
		default:
			http.Error(w, "internal server error", http.StatusInternalServerError)
		}
		return
	}

	info, err := os.Stat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if info.IsDir() {
		indexPath, idxErr := ResolveStaticPath(docRoot, path.Join(r.URL.Path, "index.html"))
		if idxErr != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		idxInfo, statErr := os.Stat(indexPath)
		if statErr != nil || !idxInfo.Mode().IsRegular() {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		target = indexPath
		info = idxInfo
	}
	if !info.Mode().IsRegular() {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	serveConfinedFile(w, r, target, info)
}

func serveConfinedFile(w http.ResponseWriter, r *http.Request, path string, info os.FileInfo) {
	f, err := os.Open(path)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer func() { _ = f.Close() }()
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func looksLikePHPRequest(p string) bool {
	lower := strings.ToLower(p)
	return strings.HasSuffix(lower, ".php") || strings.Contains(lower, ".php/")
}

func peekRequestBody(r *http.Request, limit int) ([]byte, bool) {
	if r.Body == nil || r.Body == http.NoBody || limit <= 0 {
		return nil, false
	}
	// Skip buffering WebSocket upgrades or unbounded streaming requests.
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		return nil, false
	}
	truncated := len(data) > limit
	captured := data
	if truncated {
		captured = data[:limit]
	}
	r.Body = struct {
		io.Reader
		io.Closer
	}{
		Reader: io.MultiReader(bytes.NewReader(data), r.Body),
		Closer: r.Body,
	}
	return captured, truncated
}

type tapResponseWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	maxBody     int
	body        bytes.Buffer
	truncated   bool
}

func (tw *tapResponseWriter) WriteHeader(code int) {
	if tw.wroteHeader {
		return
	}
	tw.status = code
	tw.wroteHeader = true
	tw.ResponseWriter.WriteHeader(code)
}

func (tw *tapResponseWriter) Write(p []byte) (int, error) {
	if !tw.wroteHeader {
		tw.WriteHeader(http.StatusOK)
	}
	if tw.body.Len() < tw.maxBody {
		remain := tw.maxBody - tw.body.Len()
		if len(p) > remain {
			tw.body.Write(p[:remain])
			tw.truncated = true
		} else {
			tw.body.Write(p)
		}
	} else if len(p) > 0 {
		tw.truncated = true
	}
	return tw.ResponseWriter.Write(p)
}

func (tw *tapResponseWriter) Flush() {
	if f, ok := tw.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (tw *tapResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := tw.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying response writer does not support hijacking")
	}
	return h.Hijack()
}

func (tw *tapResponseWriter) Unwrap() http.ResponseWriter {
	return tw.ResponseWriter
}
