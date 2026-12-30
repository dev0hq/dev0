package httpclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	// MaxCapturedBodyBytes caps each captured request or response body at 256 KiB.
	MaxCapturedBodyBytes = 256 << 10
	// MaxCapturedExchanges bounds the in-memory ring buffer to the last 200 exchanges.
	MaxCapturedExchanges = 200
)

var sensitiveTrafficHeaders = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true,
	"set-cookie": true, "x-api-key": true, "x-auth-token": true,
}

// CapturedExchange records one redacted HTTP request/response pair observed by TrafficProxy
// or tapped from another local proxy (e.g. internal/proxy).
type CapturedExchange struct {
	ID          string            `json:"id"`
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Host        string            `json:"host"`
	StatusCode  int               `json:"statusCode"`
	DurationMs  int64             `json:"durationMs"`
	ReqHeaders  map[string]string `json:"reqHeaders"`
	ReqBody     string            `json:"reqBody"`
	RespHeaders map[string]string `json:"respHeaders"`
	RespBody    string            `json:"respBody"`
	CapturedAt  string            `json:"capturedAt"`
	Truncated   bool              `json:"truncated"`
}

// TrafficProxyStatus describes the live state of TrafficProxy.
type TrafficProxyStatus struct {
	Running    bool   `json:"running"`
	ListenAddr string `json:"listenAddr"`
	TargetURL  string `json:"targetUrl"`
	Count      int    `json:"count"`
}

// TrafficProxy is an opt-in loopback reverse/forward HTTP proxy forwarding ONLY to explicit
// loopback or *.test targets resolving to loopback, capping bodies at 256 KiB and redacting
// sensitive headers via an injected redact helper.
type TrafficProxy struct {
	mu                    sync.Mutex
	srv                   *http.Server
	transport             *http.Transport
	listenAddr, targetURL string
	ring                  []CapturedExchange
	head, count           int
	seq                   uint64
	redact                func(string) string
	resolver              func(ctx context.Context, host string) ([]net.IPAddr, error)
	onRecord              func(CapturedExchange)
}

// SetOnRecord registers a callback invoked outside the lock whenever Record stores an exchange.
func (p *TrafficProxy) SetOnRecord(fn func(CapturedExchange)) {
	p.mu.Lock()
	p.onRecord = fn
	p.mu.Unlock()
}

// NewTrafficProxy constructs an idle TrafficProxy using redact for scrubbing values.
func NewTrafficProxy(redact func(string) string) *TrafficProxy {
	return &TrafficProxy{ring: make([]CapturedExchange, MaxCapturedExchanges), redact: redact, resolver: net.DefaultResolver.LookupIPAddr}
}

func (p *TrafficProxy) redactText(s string) string {
	if p.redact == nil || s == "" {
		return s
	}
	return p.redact(s)
}

func (p *TrafficProxy) redactHeaders(src map[string]string, h http.Header) map[string]string {
	scrub := func(k, v string) string {
		if sensitiveTrafficHeaders[strings.ToLower(strings.TrimSpace(k))] {
			return "[REDACTED]"
		}
		return p.redactText(v)
	}
	if h != nil {
		out := make(map[string]string, len(h))
		for k, vals := range h {
			out[k] = scrub(k, strings.Join(vals, ", "))
		}
		return out
	}
	out := make(map[string]string, len(src))
	for k, v := range src {
		out[k] = scrub(k, v)
	}
	return out
}

// ValidateTrafficTarget verifies rawTarget is an http/https URL pointing strictly to an
// explicit loopback host or a *.test domain resolving exclusively to loopback IPs.
func (p *TrafficProxy) ValidateTrafficTarget(ctx context.Context, rawTarget string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawTarget))
	if err != nil {
		return nil, fmt.Errorf("invalid target URL: %w", err)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if s := strings.ToLower(u.Scheme); (s != "http" && s != "https") || host == "" {
		return nil, fmt.Errorf("target URL must be a valid http or https URL with a host")
	}
	if netguard.IsLoopbackHost(host) {
		return u, nil
	}
	if strings.HasSuffix(host, ".test") {
		if _, err := p.resolveLoopbackIPs(ctx, host); err != nil {
			return nil, err
		}
		return u, nil
	}
	return nil, fmt.Errorf("traffic proxy target %q must be loopback or *.test resolving to loopback", host)
}

func (p *TrafficProxy) resolveLoopbackIPs(ctx context.Context, host string) ([]net.IPAddr, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	ips, err := p.resolver(lookupCtx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve target host %q: %w", host, err)
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("target host %q resolved to no IP addresses", host)
	}
	for _, ipAddr := range ips {
		if ipAddr.IP == nil || !ipAddr.IP.IsLoopback() {
			return nil, fmt.Errorf("refusing non-loopback IP %s for target host %q", ipAddr.IP, host)
		}
	}
	return ips, nil
}

func (p *TrafficProxy) loopbackDialContext(timeout time.Duration) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if ip := net.ParseIP(host); ip != nil {
			if !ip.IsLoopback() {
				return nil, fmt.Errorf("refusing non-loopback dial to %s", ip)
			}
			return dialer.DialContext(ctx, network, addr)
		}
		if low := strings.ToLower(strings.TrimSpace(host)); low != "localhost" && !strings.HasSuffix(low, ".test") {
			return nil, fmt.Errorf("refusing dial to non-local host %q", host)
		}
		ips, err := p.resolveLoopbackIPs(ctx, host)
		if err != nil {
			return nil, err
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
		return nil, errors.New("loopback dial failed")
	}
}

type cappedCaptureReader struct {
	rc        io.ReadCloser
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newCappedCaptureReader(rc io.ReadCloser, limit int) *cappedCaptureReader {
	if rc == nil {
		return nil
	}
	return &cappedCaptureReader{rc: rc, limit: limit}
}

func (c *cappedCaptureReader) Read(p []byte) (int, error) {
	n, err := c.rc.Read(p)
	if n > 0 {
		c.mu.Lock()
		if rem := c.limit - c.buf.Len(); rem > 0 {
			take := min(n, rem)
			if take < n {
				c.truncated = true
			}
			_, _ = c.buf.Write(p[:take])
		} else {
			c.truncated = true
		}
		c.mu.Unlock()
	}
	return n, err
}

func (c *cappedCaptureReader) Close() error { return c.rc.Close() }

func (c *cappedCaptureReader) snapshot() (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String(), c.truncated
}

type (
	captureContextKey struct{}
	captureState      struct {
		target      *url.URL
		respHeaders map[string]string
		respStatus  int
		respCap     *cappedCaptureReader
	}
)

// Start begins listening on listenAddr (default "127.0.0.1:0") and forwarding requests
// to targetURL. Both listenAddr and targetURL fail closed against non-loopback hosts.
func (p *TrafficProxy) Start(listenAddr, targetURL string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.srv != nil {
		return errors.New("traffic proxy is already running")
	}
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	lhost, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if !netguard.IsLoopbackHost(lhost) {
		return fmt.Errorf("traffic proxy listen host %q must be loopback", lhost)
	}
	target, err := p.ValidateTrafficTarget(context.Background(), targetURL)
	if err != nil {
		return err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen traffic proxy %s: %w", addr, err)
	}
	tr := &http.Transport{
		DialContext: p.loopbackDialContext(10 * time.Second), MaxIdleConnsPerHost: 10,
		IdleConnTimeout: 60 * time.Second, TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	rp := &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(pr *httputil.ProxyRequest) {
			eff := target
			if st, ok := pr.In.Context().Value(captureContextKey{}).(*captureState); ok && st != nil && st.target != nil {
				eff = st.target
			}
			if pr.In.URL.IsAbs() {
				pr.Out.URL.Scheme, pr.Out.URL.Host, pr.Out.Host = eff.Scheme, eff.Host, eff.Host
				return
			}
			pr.SetURL(eff)
		},
		ModifyResponse: func(resp *http.Response) error {
			if st, ok := resp.Request.Context().Value(captureContextKey{}).(*captureState); ok && st != nil {
				st.respStatus, st.respHeaders = resp.StatusCode, p.redactHeaders(nil, resp.Header)
				if st.respCap = newCappedCaptureReader(resp.Body, MaxCapturedBodyBytes); st.respCap != nil {
					resp.Body = st.respCap
				}
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, r *http.Request, proxyErr error) {
			if st, ok := r.Context().Value(captureContextKey{}).(*captureState); ok && st != nil {
				st.respStatus, st.respHeaders = http.StatusBadGateway, map[string]string{"Content-Type": "text/plain; charset=utf-8"}
			}
			http.Error(rw, fmt.Sprintf("traffic proxy error: %v", proxyErr), http.StatusBadGateway)
		},
	}
	srv := &http.Server{
		Addr: ln.Addr().String(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second,
		Handler: http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { p.serve(rw, r, target, rp) }),
	}
	p.srv, p.transport, p.listenAddr, p.targetURL = srv, tr, ln.Addr().String(), target.String()
	go func(s *http.Server, l net.Listener) { _ = s.Serve(l) }(srv, ln)
	return nil
}

func (p *TrafficProxy) serve(rw http.ResponseWriter, r *http.Request, defaultTarget *url.URL, rp *httputil.ReverseProxy) {
	if r.Method == http.MethodConnect {
		http.Error(rw, "CONNECT tunneling is disabled", http.StatusMethodNotAllowed)
		return
	}
	effTarget := defaultTarget
	if r.URL.IsAbs() {
		validated, err := p.ValidateTrafficTarget(r.Context(), r.URL.String())
		if err != nil {
			http.Error(rw, err.Error(), http.StatusForbidden)
			return
		}
		effTarget = validated
	}
	start := time.Now()
	reqCap := newCappedCaptureReader(r.Body, MaxCapturedBodyBytes)
	if reqCap != nil {
		r.Body = reqCap
	}
	st := &captureState{target: effTarget}
	r = r.WithContext(context.WithValue(r.Context(), captureContextKey{}, st))
	reqHeaders := p.redactHeaders(nil, r.Header)
	displayURL := r.URL.RequestURI()
	if !r.URL.IsAbs() {
		displayURL = strings.TrimRight(effTarget.String(), "/") + r.URL.RequestURI()
	}
	rp.ServeHTTP(rw, r)

	reqBody, reqTrunc := reqCap.snapshot()
	respBody, respTrunc := st.respCap.snapshot()
	p.Record(CapturedExchange{
		Method: r.Method, URL: displayURL, Host: effTarget.Host, StatusCode: st.respStatus,
		DurationMs: time.Since(start).Milliseconds(), ReqHeaders: reqHeaders, ReqBody: reqBody,
		RespHeaders: st.respHeaders, RespBody: respBody,
		CapturedAt: time.Now().UTC().Format(time.RFC3339Nano), Truncated: reqTrunc || respTrunc,
	})
}

// Stop gracefully shuts down the running traffic proxy if active.
func (p *TrafficProxy) Stop() error {
	p.mu.Lock()
	srv := p.srv
	tr := p.transport
	p.srv, p.transport, p.listenAddr = nil, nil, ""
	p.mu.Unlock()
	if tr != nil {
		tr.CloseIdleConnections()
	}
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := srv.Shutdown(ctx)
	if tr != nil {
		tr.CloseIdleConnections()
	}
	return err
}

// Status returns the current listener and buffer status snapshot.
func (p *TrafficProxy) Status() TrafficProxyStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return TrafficProxyStatus{Running: p.srv != nil, ListenAddr: p.listenAddr, TargetURL: p.targetURL, Count: p.count}
}

// Record redacts sensitive fields and appends ex to the bounded ring buffer.
// External proxies (such as internal/proxy in v3.0) can tap exchanges directly here.
func (p *TrafficProxy) Record(ex CapturedExchange) {
	ex.URL = p.redactText(ex.URL)
	ex.ReqHeaders, ex.RespHeaders = p.redactHeaders(ex.ReqHeaders, nil), p.redactHeaders(ex.RespHeaders, nil)
	ex.ReqBody, ex.Truncated = p.capRedact(ex.ReqBody, ex.Truncated)
	ex.RespBody, ex.Truncated = p.capRedact(ex.RespBody, ex.Truncated)
	if ex.CapturedAt == "" {
		ex.CapturedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	p.mu.Lock()
	p.seq++
	if ex.ID == "" {
		ex.ID = fmt.Sprintf("tx-%d-%d", time.Now().UnixMilli(), p.seq)
	}
	if len(p.ring) != MaxCapturedExchanges {
		p.ring, p.head, p.count = make([]CapturedExchange, MaxCapturedExchanges), 0, 0
	}
	if p.count < MaxCapturedExchanges {
		p.ring[(p.head+p.count)%MaxCapturedExchanges] = ex
		p.count++
	} else {
		p.ring[p.head] = ex
		p.head = (p.head + 1) % MaxCapturedExchanges
	}
	cb := p.onRecord
	var notifyEx CapturedExchange
	if cb != nil {
		notifyEx = ex
		notifyEx.ReqHeaders = maps.Clone(ex.ReqHeaders)
		notifyEx.RespHeaders = maps.Clone(ex.RespHeaders)
	}
	p.mu.Unlock()
	if cb != nil {
		cb(notifyEx)
	}
}

// List returns up to limit most recent captured exchanges (newest first).
func (p *TrafficProxy) List(limit int) []CapturedExchange {
	if limit <= 0 || limit > MaxCapturedExchanges {
		limit = MaxCapturedExchanges
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	n := min(p.count, limit)
	out := make([]CapturedExchange, 0, n)
	for i := p.count - 1; i >= p.count-n; i-- {
		cp := p.ring[(p.head+i)%MaxCapturedExchanges]
		cp.ReqHeaders, cp.RespHeaders = maps.Clone(cp.ReqHeaders), maps.Clone(cp.RespHeaders)
		out = append(out, cp)
	}
	return out
}

// Clear drops all captured exchanges from the ring buffer.
func (p *TrafficProxy) Clear() {
	p.mu.Lock()
	clear(p.ring)
	p.head, p.count = 0, 0
	p.mu.Unlock()
}

func (p *TrafficProxy) capRedact(body string, trunc bool) (string, bool) {
	if len(body) > MaxCapturedBodyBytes {
		body, trunc = body[:MaxCapturedBodyBytes], true
	}
	return p.redactText(body), trunc
}
