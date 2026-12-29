package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/proxy"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	// EventProxyTap is published by dev0d whenever the daemon-owned native proxy observes a request.
	EventProxyTap = "proxy:tap"

	// DefaultProxyTapRingSize bounds the in-memory non-blocking proxy tap ring buffer.
	DefaultProxyTapRingSize = 256

	maxProxyTapBodyBytes    = 64 << 10 // 64 KiB per body so IPC frames stay well under 1 MiB.
	defaultProxyStopTimeout = 3 * time.Second
)

// ProxyTapEvent is the bounded, JSON-serializable proxy request/response event emitted over IPC.
type ProxyTapEvent struct {
	Method      string            `json:"method"`
	URL         string            `json:"url"`
	Host        string            `json:"host"`
	StatusCode  int               `json:"statusCode"`
	DurationMs  int64             `json:"durationMs"`
	ReqHeaders  map[string]string `json:"reqHeaders,omitempty"`
	RespHeaders map[string]string `json:"respHeaders,omitempty"`
	ReqBody     string            `json:"reqBody,omitempty"`
	RespBody    string            `json:"respBody,omitempty"`
	Truncated   bool              `json:"truncated,omitempty"`
	CapturedAt  string            `json:"capturedAt,omitempty"`
	RouteDomain string            `json:"routeDomain,omitempty"`
	Runtime     string            `json:"runtime,omitempty"`
}

func isSensitiveTapHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "proxy-authorization", "cookie", "set-cookie", "x-api-key":
		return true
	default:
		return false
	}
}

func flattenTapHeaders(h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vals := range h {
		if isSensitiveTapHeader(k) {
			out[k] = "[REDACTED]"
			continue
		}
		out[k] = strings.Join(vals, ", ")
	}
	return out
}

func capTapBody(b []byte, limit int) (string, bool) {
	if len(b) == 0 || limit <= 0 {
		return "", false
	}
	if len(b) > limit {
		return string(b[:limit]), true
	}
	return string(b), false
}

func isSensitiveTapQueryParam(name string) bool {
	k := strings.ToLower(strings.TrimSpace(name))
	switch k {
	case "key", "pass", "pwd", "sig", "auth", "authorization", "code", "session", "session_id", "sessionid", "sid", "cookie", "csrf", "csrftoken", "private_key", "x-amz-credential", "x-amz-security-token", "x-amz-signature":
		return true
	}
	return strings.Contains(k, "token") ||
		strings.Contains(k, "secret") ||
		strings.Contains(k, "password") ||
		strings.Contains(k, "passwd") ||
		strings.Contains(k, "api_key") ||
		strings.Contains(k, "apikey") ||
		strings.Contains(k, "signature")
}

func redactTapURL(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return store.Redact(trimmed)
	}
	if u.RawQuery != "" {
		q := u.Query()
		for k, vals := range q {
			if isSensitiveTapQueryParam(k) {
				for i := range vals {
					vals[i] = "[REDACTED]"
				}
				q[k] = vals
				continue
			}
			for i, v := range vals {
				vals[i] = store.Redact(v)
			}
			q[k] = vals
		}
		u.RawQuery = q.Encode()
	}
	if u.Fragment != "" {
		u.Fragment = store.Redact(u.Fragment)
	}
	return store.Redact(u.String())
}

// ProxyTapEventFromTap converts a proxy.TapEvent into a bounded IPC-safe ProxyTapEvent,
// redacting sensitive headers, query parameters, and request/response bodies to stay within IPC limits.
func ProxyTapEventFromTap(ev proxy.TapEvent) ProxyTapEvent {
	capturedAt := ""
	if !ev.CapturedAt.IsZero() {
		capturedAt = ev.CapturedAt.UTC().Format(time.RFC3339Nano)
	}
	reqBody, reqCut := capTapBody(ev.ReqBody, maxProxyTapBodyBytes)
	respBody, respCut := capTapBody(ev.RespBody, maxProxyTapBodyBytes)
	reqBody = store.Redact(reqBody)
	respBody = store.Redact(respBody)
	if len(reqBody) > maxProxyTapBodyBytes {
		reqBody = reqBody[:maxProxyTapBodyBytes]
		reqCut = true
	}
	if len(respBody) > maxProxyTapBodyBytes {
		respBody = respBody[:maxProxyTapBodyBytes]
		respCut = true
	}
	return ProxyTapEvent{
		Method:      ev.Method,
		URL:         redactTapURL(ev.URL),
		Host:        ev.Host,
		StatusCode:  ev.StatusCode,
		DurationMs:  ev.DurationMs,
		ReqHeaders:  flattenTapHeaders(ev.ReqHeaders),
		RespHeaders: flattenTapHeaders(ev.RespHeaders),
		ReqBody:     reqBody,
		RespBody:    respBody,
		Truncated:   ev.Truncated || reqCut || respCut,
		CapturedAt:  capturedAt,
		RouteDomain: ev.RouteDomain,
		Runtime:     ev.Runtime,
	}
}

// ProxyTapRing is a bounded, non-blocking ring buffer and optional async IPC event fan-out
// for proxy tap events. When the outbound queue is full, Push drops the event immediately
// and increments the drop counter so slow IPC consumers never stall proxy requests.
type ProxyTapRing struct {
	mu      sync.Mutex
	buf     []ProxyTapEvent
	head    int
	count   int
	cap     int
	dropped atomic.Uint64

	ch        chan ProxyTapEvent
	publish   func(event string, payload any) error
	done      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
	wg        sync.WaitGroup
}

// NewProxyTapRing constructs a bounded ProxyTapRing. When publish is non-nil, pushed events
// are dispatched asynchronously on a single worker goroutine as EventProxyTap frames.
func NewProxyTapRing(capacity int, publish func(event string, payload any) error) *ProxyTapRing {
	if capacity <= 0 {
		capacity = DefaultProxyTapRingSize
	}
	r := &ProxyTapRing{
		buf:     make([]ProxyTapEvent, capacity),
		cap:     capacity,
		publish: publish,
		done:    make(chan struct{}),
	}
	if publish != nil {
		r.ch = make(chan ProxyTapEvent, capacity)
		r.wg.Add(1)
		go r.drain()
	}
	return r
}

func (r *ProxyTapRing) drain() {
	defer r.wg.Done()
	for {
		select {
		case <-r.done:
			return
		case ev := <-r.ch:
			_ = r.publish(EventProxyTap, ev)
		}
	}
}

// Push records ev in the ring buffer and queues it for non-blocking IPC fan-out.
// It returns false if the event was dropped due to backpressure or shutdown.
func (r *ProxyTapRing) Push(ev ProxyTapEvent) bool {
	if r == nil || r.closed.Load() {
		if r != nil {
			r.dropped.Add(1)
		}
		return false
	}

	r.mu.Lock()
	wasFull := r.count == r.cap
	r.buf[r.head] = ev
	r.head = (r.head + 1) % r.cap
	if !wasFull {
		r.count++
	}
	r.mu.Unlock()

	if r.ch == nil {
		if wasFull {
			r.dropped.Add(1)
			return false
		}
		return true
	}

	// Never close r.ch so concurrent Push calls cannot panic during Close.
	select {
	case r.ch <- ev:
		return true
	default:
		r.dropped.Add(1)
		return false
	}
}

// Recent returns up to limit most recently pushed events, newest first.
func (r *ProxyTapRing) Recent(limit int) []ProxyTapEvent {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.count == 0 {
		return []ProxyTapEvent{}
	}
	n := r.count
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]ProxyTapEvent, n)
	for i := 0; i < n; i++ {
		idx := (r.head - 1 - i + r.cap) % r.cap
		out[i] = r.buf[idx]
	}
	return out
}

// Dropped returns the cumulative number of dropped tap events.
func (r *ProxyTapRing) Dropped() uint64 {
	if r == nil {
		return 0
	}
	return r.dropped.Load()
}

// Len returns the number of events currently retained in the ring buffer.
func (r *ProxyTapRing) Len() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.count
}

// Cap returns the ring buffer capacity.
func (r *ProxyTapRing) Cap() int {
	if r == nil {
		return 0
	}
	return r.cap
}

// Close stops the async IPC fan-out worker and waits for it to exit.
func (r *ProxyTapRing) Close() {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		r.closed.Store(true)
		close(r.done)
		r.wg.Wait()
	})
}

// LiveProxyConfig configures daemon-owned native reverse proxy runtime hooks.
type LiveProxyConfig struct {
	// LoadConfig returns the current dev0 configuration. Required.
	LoadConfig func() (config.Config, error)
	// LoadPaths optionally supplies config.Paths so local CA trust (dev0-root-ca.crt) is wired.
	LoadPaths func() config.Paths
	// OnConfigLoad is optionally invoked with each loaded config (e.g. to refresh daemon ownership flags).
	OnConfigLoad func(cfg config.Config)
	// LoadRoutes builds the active route table for cfg. Optional (defaults to empty).
	LoadRoutes func(cfg config.Config) ([]proxy.Route, error)
	// Publish forwards non-blocking daemon IPC events (typically srv.Publish). Optional.
	Publish func(event string, payload any) error
	// Log receives structured proxy lifecycle and fallback messages. Optional.
	Log func(level, msg string)
	// TapRingSize bounds the non-blocking IPC tap ring buffer (default DefaultProxyTapRingSize).
	TapRingSize int
	// StopTimeout bounds graceful listener shutdown (default 3s).
	StopTimeout time.Duration
}

// LiveProxyHooks implements ProxyOwnerHook backed by a real internal/proxy.Server
// built via the shared proxy.NewServerFromConfig factory.
type LiveProxyHooks struct {
	cfg     LiveProxyConfig
	tapRing *ProxyTapRing

	opMu sync.Mutex // serializes Start/Reload/Stop lifecycle transitions

	mu               sync.RWMutex
	srv              *proxy.Server
	bindAddr         string
	httpAddr         string
	httpsAddr        string
	fcgiKeepAlive    bool
	httpOnlyFallback bool
	routeCount       int
	lastErr          string
}

// NewLiveProxyHooks constructs live ProxyOwnerHook callbacks backed by internal/proxy.Server.
func NewLiveProxyHooks(cfg LiveProxyConfig) *LiveProxyHooks {
	if cfg.StopTimeout <= 0 {
		cfg.StopTimeout = defaultProxyStopTimeout
	}
	return &LiveProxyHooks{
		cfg:     cfg,
		tapRing: NewProxyTapRing(cfg.TapRingSize, cfg.Publish),
	}
}

// TapRing returns the bounded non-blocking tap ring buffer owned by these hooks.
func (h *LiveProxyHooks) TapRing() *ProxyTapRing {
	if h == nil {
		return nil
	}
	return h.tapRing
}

// DroppedTapEvents returns the cumulative count of dropped proxy tap events.
func (h *LiveProxyHooks) DroppedTapEvents() uint64 {
	if h == nil || h.tapRing == nil {
		return 0
	}
	return h.tapRing.Dropped()
}

func (h *LiveProxyHooks) logf(level, format string, args ...any) {
	if h.cfg.Log != nil {
		h.cfg.Log(level, fmt.Sprintf(format, args...))
	}
}

func (h *LiveProxyHooks) handleTap(ev proxy.TapEvent) {
	h.tapRing.Push(ProxyTapEventFromTap(ev))
}

// Status returns a live snapshot of the daemon-owned proxy server.
func (h *LiveProxyHooks) Status() ProxyOwnerStatus {
	h.mu.RLock()
	srv := h.srv
	routes := h.routeCount
	keepAlive := h.fcgiKeepAlive
	httpOnly := h.httpOnlyFallback
	lastErr := h.lastErr
	h.mu.RUnlock()

	st := ProxyOwnerStatus{
		Engine:           "native",
		Routes:           routes,
		DroppedTapEvents: h.DroppedTapEvents(),
		FastCGIKeepAlive: keepAlive,
		HTTPOnlyFallback: httpOnly,
		LastError:        lastErr,
	}
	if srv != nil && srv.Running() {
		st.Running = true
		st.HTTPPort = proxy.ParseListenPort(srv.HTTPAddr())
		st.HTTPSPort = proxy.ParseListenPort(srv.HTTPSAddr())
		st.FastCGIKeepAlive = srv.FastCGIKeepAlive()
	}
	return st
}

// Start starts (or reloads if already running) the native proxy using the shared config factory.
func (h *LiveProxyHooks) Start(ctx context.Context) (ProxyOwnerStatus, error) {
	return h.Reload(ctx)
}

// Reload applies the latest config and routes, hot-reloading routes when listener config
// is unchanged or restarting the underlying proxy.Server otherwise.
func (h *LiveProxyHooks) Reload(ctx context.Context) (ProxyOwnerStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if h.cfg.LoadConfig == nil {
		return h.Status(), errors.New("live proxy hooks missing LoadConfig")
	}

	h.opMu.Lock()
	defer h.opMu.Unlock()

	cfg, err := h.cfg.LoadConfig()
	if err != nil {
		h.setError(err.Error())
		return h.Status(), fmt.Errorf("load proxy config: %w", err)
	}
	if h.cfg.OnConfigLoad != nil {
		h.cfg.OnConfigLoad(cfg)
	}
	var routes []proxy.Route
	if h.cfg.LoadRoutes != nil {
		routes, err = h.cfg.LoadRoutes(cfg)
		if err != nil {
			h.setError(err.Error())
			return h.Status(), fmt.Errorf("load proxy routes: %w", err)
		}
	}

	bindAddr, httpAddr, httpsAddr := proxy.ResolveAddrs(cfg)
	var tapFn proxy.TapFunc
	if cfg.Proxy.TrafficCapture {
		tapFn = h.handleTap
	}

	h.mu.RLock()
	srv := h.srv
	prevHTTP := h.httpAddr
	prevHTTPS := h.httpsAddr
	prevFallback := h.httpOnlyFallback
	sameCfg := srv != nil && srv.Running() &&
		h.bindAddr == bindAddr &&
		prevHTTP == httpAddr &&
		prevHTTPS == httpsAddr &&
		h.fcgiKeepAlive == cfg.Proxy.FastCGIKeepAlive
	h.mu.RUnlock()

	retryHTTPS := sameCfg && prevFallback && httpsAddr != "" && probeTCPBindable(httpsAddr)
	if sameCfg && !retryHTTPS {
		srv.SetTap(tapFn)
		if rErr := srv.Reload(routes); rErr != nil {
			h.setError(rErr.Error())
			h.logf("warn", "native proxy reload failed: %v", rErr)
			return h.Status(), rErr
		}
		h.mu.Lock()
		h.routeCount = len(routes)
		if !h.httpOnlyFallback {
			h.lastErr = ""
		}
		h.mu.Unlock()
		h.logf("ok", "native proxy reloaded %d route(s)", len(routes))
		return h.Status(), nil
	}

	// Validate new server configuration & route table BEFORE stopping the live listener.
	var paths config.Paths
	if h.cfg.LoadPaths != nil {
		paths = h.cfg.LoadPaths()
	}
	newSrv, sErr := proxy.NewServerFromConfigWithPaths(cfg, paths, routes, tapFn, func(format string, args ...any) {
		h.logf("warn", format, args...)
	})
	if sErr != nil {
		h.setError(sErr.Error())
		h.logf("err", "native proxy init failed (keeping existing listener): %v", sErr)
		return h.Status(), sErr
	}

	// When moving to non-overlapping addresses, bind the replacement before stopping the old listener.
	canBindBeforeStop := srv != nil && srv.Running() &&
		prevHTTP != httpAddr && prevHTTP != httpsAddr &&
		prevHTTPS != httpAddr && prevHTTPS != httpsAddr
	if !canBindBeforeStop {
		h.stopLocked()
	}

	httpOnly, fallbackErr, startErr := newSrv.StartWithHTTPFallback(ctx)
	if startErr != nil {
		if canBindBeforeStop {
			h.setError(startErr.Error())
			h.logf("err", "native proxy start failed (%s / %s); keeping existing listener: %v", httpAddr, httpsAddr, startErr)
			return h.Status(), startErr
		}
		h.mu.Lock()
		h.routeCount = len(routes)
		h.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
		h.httpOnlyFallback = false
		h.lastErr = startErr.Error()
		h.mu.Unlock()
		h.logf("err", "native proxy start failed (%s / %s): %v", httpAddr, httpsAddr, startErr)
		return h.Status(), startErr
	}
	if canBindBeforeStop {
		h.stopLocked()
	}

	lastErr := ""
	if httpOnly && fallbackErr != nil {
		lastErr = fallbackErr.Error()
	}
	h.mu.Lock()
	h.srv = newSrv
	h.bindAddr = bindAddr
	h.httpAddr = httpAddr
	h.httpsAddr = httpsAddr
	h.fcgiKeepAlive = cfg.Proxy.FastCGIKeepAlive
	h.httpOnlyFallback = httpOnly
	h.routeCount = len(routes)
	h.lastErr = lastErr
	h.mu.Unlock()

	if httpOnly {
		h.logf("warn", "native proxy listening on %s (HTTP-only fallback; https bind failed: %v) with %d route(s)", newSrv.HTTPAddr(), fallbackErr, len(routes))
	} else {
		h.logf("ok", "native proxy listening on %s (https %s) with %d route(s)", newSrv.HTTPAddr(), newSrv.HTTPSAddr(), len(routes))
	}
	return h.Status(), nil
}

func probeTCPBindable(addr string) bool {
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

// Stop gracefully shuts down the running native proxy listener(s) while leaving the tap ring usable.
func (h *LiveProxyHooks) Stop(ctx context.Context) error {
	h.opMu.Lock()
	defer h.opMu.Unlock()
	return h.stopWithCtx(ctx)
}

// Close stops the proxy server and terminates the async tap ring fan-out worker.
func (h *LiveProxyHooks) Close() error {
	err := h.Stop(context.Background())
	h.tapRing.Close()
	return err
}

func (h *LiveProxyHooks) stopLocked() {
	_ = h.stopWithCtx(context.Background())
}

func (h *LiveProxyHooks) stopWithCtx(ctx context.Context) error {
	h.mu.Lock()
	srv := h.srv
	h.srv = nil
	h.bindAddr = ""
	h.httpAddr = ""
	h.httpsAddr = ""
	h.httpOnlyFallback = false
	h.routeCount = 0
	h.lastErr = ""
	h.mu.Unlock()
	if srv == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	stopCtx, cancel := context.WithTimeout(ctx, h.cfg.StopTimeout)
	defer cancel()
	return srv.Stop(stopCtx)
}

func (h *LiveProxyHooks) setError(msg string) {
	h.mu.Lock()
	h.lastErr = strings.TrimSpace(msg)
	h.mu.Unlock()
}
