package httpclient

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	maxPrettyJSONBytes  = 256 << 10 // 256 KiB
	maxPrettyJSONDepth  = 32
	maxWebhookEvents    = 100
	maxWebhookBodyBytes = 128 << 10 // 128 KiB per event
)

var (
	verifiedHTTPClient = &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     60 * time.Second,
		},
	}
	localInsecureHTTPClient = &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     60 * time.Second,
			TLSClientConfig:     &tls.Config{InsecureSkipVerify: true},
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			if !isLocalURL(req.URL) {
				return fmt.Errorf("refusing redirect from local TLS-skip client to non-local host %q", req.URL.Hostname())
			}
			return nil
		},
	}
)

func isLocalURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	return host == "127.0.0.1" || host == "::1" || host == "localhost" || strings.HasSuffix(host, ".test")
}

func jsonDepthWithin(data []byte, maxDepth int) bool {
	depth := 0
	inString := false
	escaped := false
	for _, b := range data {
		if inString {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
				continue
			}
			if b == '"' {
				inString = false
			}
			continue
		}
		switch b {
		case '"':
			inString = true
		case '{', '[':
			depth++
			if depth > maxDepth {
				return false
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return true
}

// Request describes a manual HTTP request executed from the dev0 API tester.
type Request struct {
	Method           string            `json:"method"`
	URL              string            `json:"url"`
	Headers          map[string]string `json:"headers"`
	Body             string            `json:"body"`
	TimeoutSec       int               `json:"timeoutSec,omitempty"`
	AuthType         string            `json:"authType,omitempty"` // none | bearer | basic | api-key
	AuthUser         string            `json:"authUser,omitempty"`
	AuthToken        string            `json:"authToken,omitempty"`
	AuthHeader       string            `json:"authHeader,omitempty"`
	Multipart        map[string]string `json:"multipart,omitempty"`
	SecretRef        string            `json:"secretRef,omitempty"`
	HasAuthSecret    bool              `json:"hasAuthSecret,omitempty"`
	SecretHeaderKeys []string          `json:"secretHeaderKeys,omitempty"`
}

// Response captures status, headers, timing, and pretty-printed body.
type Response struct {
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	DurationMs int64             `json:"durationMs"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
	Timings    *TimingBreakdown  `json:"timings,omitempty"`
}

// ToCurl formats req as a portable cURL command string with all auth tokens,
// sensitive headers, and sensitive multipart values replaced by [REDACTED].
func ToCurl(req Request) string {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	safeMethod := true
	for i := 0; i < len(method); i++ {
		if method[i] < 'A' || method[i] > 'Z' {
			safeMethod = false
			break
		}
	}
	methodArg := method
	if !safeMethod {
		methodArg = shellQuote(method)
	}
	parts := []string{"curl", "-X", methodArg, shellQuote(strings.TrimSpace(req.URL))}
	hdrs := make(map[string]string, len(req.Headers)+1)
	for k, v := range req.Headers {
		if strings.TrimSpace(k) != "" {
			if IsSecretVarName(k) {
				hdrs[k] = "[REDACTED]"
			} else {
				hdrs[k] = v
			}
		}
	}
	switch strings.ToLower(strings.TrimSpace(req.AuthType)) {
	case "bearer":
		if req.AuthToken != "" || req.HasAuthSecret {
			hdrs["Authorization"] = "Bearer [REDACTED]"
		}
	case "basic":
		if req.AuthUser != "" || req.AuthToken != "" || req.HasAuthSecret {
			user := req.AuthUser
			if user == "" {
				user = "[REDACTED]"
			}
			parts = append(parts, "-u", shellQuote(user+":[REDACTED]"))
		}
	case "api-key":
		hdr := strings.TrimSpace(req.AuthHeader)
		if hdr == "" {
			hdr = "X-Api-Key"
		}
		if req.AuthToken != "" || req.HasAuthSecret {
			hdrs[hdr] = "[REDACTED]"
		}
	}
	keys := make([]string, 0, len(hdrs))
	for k := range hdrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, "-H", shellQuote(k+": "+hdrs[k]))
	}
	if len(req.Multipart) > 0 {
		mkeys := make([]string, 0, len(req.Multipart))
		for k := range req.Multipart {
			mkeys = append(mkeys, k)
		}
		sort.Strings(mkeys)
		for _, k := range mkeys {
			val := req.Multipart[k]
			if IsSecretVarName(k) {
				val = "[REDACTED]"
			}
			parts = append(parts, "-F", shellQuote(k+"="+val))
		}
	} else if req.Body != "" {
		parts = append(parts, "--data-raw", shellQuote(req.Body))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// Send executes an HTTP request (allows local self-signed certs for *.test domains).
func Send(req Request) (Response, error) {
	return SendWithContext(context.Background(), req)
}

// SendWithContext executes an HTTP request honoring ctx cancellation, per-request timeout,
// auth helpers, and optional multipart/form-data fields.
func SendWithContext(parentCtx context.Context, req Request) (Response, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	target := strings.TrimSpace(req.URL)
	parsedURL, err := url.Parse(target)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return Response{}, fmt.Errorf("URL must be a valid http:// or https:// URL")
	}

	timeout := 20 * time.Second
	if req.TimeoutSec > 0 && req.TimeoutSec <= 120 {
		timeout = time.Duration(req.TimeoutSec) * time.Second
	}
	ctx, cancel := context.WithTimeout(parentCtx, timeout)
	defer cancel()

	var bodyReader io.Reader
	contentTypeOverride := ""
	if len(req.Multipart) > 0 {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		keys := make([]string, 0, len(req.Multipart))
		for k := range req.Multipart {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := mw.WriteField(k, req.Multipart[k]); err != nil {
				return Response{}, err
			}
		}
		if err := mw.Close(); err != nil {
			return Response{}, err
		}
		bodyReader = &buf
		contentTypeOverride = mw.FormDataContentType()
	} else {
		bodyReader = strings.NewReader(req.Body)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, target, bodyReader)
	if err != nil {
		return Response{}, err
	}
	for k, v := range req.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}
	if contentTypeOverride != "" {
		httpReq.Header.Set("Content-Type", contentTypeOverride)
	}
	switch strings.ToLower(strings.TrimSpace(req.AuthType)) {
	case "bearer":
		if req.AuthToken != "" {
			httpReq.Header.Set("Authorization", "Bearer "+req.AuthToken)
		}
	case "basic":
		if req.AuthUser != "" || req.AuthToken != "" {
			token := base64.StdEncoding.EncodeToString([]byte(req.AuthUser + ":" + req.AuthToken))
			httpReq.Header.Set("Authorization", "Basic "+token)
		}
	case "api-key":
		if req.AuthToken != "" {
			hdr := strings.TrimSpace(req.AuthHeader)
			if hdr == "" {
				hdr = "X-Api-Key"
			}
			httpReq.Header.Set(hdr, req.AuthToken)
		}
	}

	client := verifiedHTTPClient
	if isLocalURL(parsedURL) {
		client = localInsecureHTTPClient
	}
	start := time.Now()
	trace := newTraceRecorder(start)
	httpReq = httpReq.WithContext(trace.withContext(ctx))
	resp, err := client.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	doneAt := time.Now()
	body := string(raw)
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "json") && len(raw) <= maxPrettyJSONBytes && jsonDepthWithin(raw, maxPrettyJSONDepth) {
		var pretty bytes.Buffer
		if json.Indent(&pretty, raw, "", "  ") == nil {
			body = pretty.String()
		}
	}
	hdrs := make(map[string]string, len(resp.Header))
	for k, v := range resp.Header {
		hdrs[k] = strings.Join(v, ", ")
	}
	return Response{
		Status:     resp.StatusCode,
		StatusText: resp.Status,
		DurationMs: doneAt.Sub(start).Milliseconds(),
		Headers:    hdrs,
		Body:       body,
		Timings:    trace.finalize(doneAt),
	}, nil
}

// WebhookMock configures custom webhook responses, optional delay, and HMAC-SHA256 verification.
type WebhookMock struct {
	Status     int               `json:"status"`
	Headers    map[string]string `json:"headers,omitempty"`
	Body       string            `json:"body,omitempty"`
	DelayMs    int               `json:"delayMs,omitempty"`
	HMACHeader string            `json:"hmacHeader,omitempty"`
	HMACSecret string            `json:"hmacSecret,omitempty"`
}

// WebhookEvent records one captured inbound HTTP callback.
type WebhookEvent struct {
	ID        string            `json:"id"`
	Time      string            `json:"time"`
	Method    string            `json:"method"`
	Path      string            `json:"path"`
	Headers   map[string]string `json:"headers"`
	Body      string            `json:"body"`
	HMACValid *bool             `json:"hmacValid,omitempty"`
}

// WebhookServer listens on loopback (127.0.0.1:<port>) to capture and replay webhooks.
type WebhookServer struct {
	mu      sync.Mutex
	srv     *http.Server
	port    int
	events  []WebhookEvent
	head    int
	count   int
	seq     int
	mock    WebhookMock
	onEvent func(WebhookEvent)
}

func NewWebhookServer() *WebhookServer {
	return &WebhookServer{events: make([]WebhookEvent, maxWebhookEvents)}
}

// SetOnEvent registers a persistence callback invoked whenever a webhook event is captured.
func (w *WebhookServer) SetOnEvent(fn func(WebhookEvent)) {
	w.mu.Lock()
	w.onEvent = fn
	w.mu.Unlock()
}

// SetMock updates the custom response mock and optional HMAC verification settings.
func (w *WebhookServer) SetMock(mock WebhookMock) {
	if mock.Status != 0 && (mock.Status < 100 || mock.Status > 599) {
		mock.Status = 200
	}
	if mock.DelayMs < 0 {
		mock.DelayMs = 0
	}
	if mock.DelayMs > 10000 {
		mock.DelayMs = 10000
	}
	if mock.Headers != nil {
		cp := make(map[string]string, len(mock.Headers))
		for k, v := range mock.Headers {
			cp[k] = v
		}
		mock.Headers = cp
	}
	w.mu.Lock()
	w.mock = mock
	w.mu.Unlock()
}

// GetMock returns a copy of the active webhook mock configuration.
func (w *WebhookServer) GetMock() WebhookMock {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.mock
	if m.Headers != nil {
		cp := make(map[string]string, len(m.Headers))
		for k, v := range m.Headers {
			cp[k] = v
		}
		m.Headers = cp
	}
	return m
}

// SeedEvents restores persisted webhook events into the ring buffer (oldest to newest expected).
func (w *WebhookServer) SeedEvents(events []WebhookEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, ev := range events {
		w.appendEventLocked(ev)
		w.seq++
	}
}

// DeleteEvent removes a single webhook event by ID from the ring buffer.
func (w *WebhookServer) DeleteEvent(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	kept := make([]WebhookEvent, 0, w.count)
	removed := false
	for i := 0; i < w.count; i++ {
		ev := w.events[(w.head+i)%maxWebhookEvents]
		if ev.ID == id {
			removed = true
			continue
		}
		kept = append(kept, ev)
	}
	if !removed {
		return false
	}
	clear(w.events)
	w.head = 0
	w.count = 0
	for _, ev := range kept {
		w.appendEventLocked(ev)
	}
	return true
}

func verifyWebhookHMAC(secret, sigHeader string, rawBody []byte) bool {
	if secret == "" || strings.TrimSpace(sigHeader) == "" {
		return false
	}
	sig := strings.TrimSpace(sigHeader)
	sig = strings.TrimPrefix(strings.ToLower(sig), "sha256=")
	got, err := hex.DecodeString(sig)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	expected := mac.Sum(nil)
	return hmac.Equal(got, expected)
}

func (w *WebhookServer) appendEventLocked(ev WebhookEvent) {
	if len(w.events) != maxWebhookEvents {
		w.events = make([]WebhookEvent, maxWebhookEvents)
		w.head = 0
		w.count = 0
	}
	if w.count < maxWebhookEvents {
		w.events[(w.head+w.count)%maxWebhookEvents] = ev
		w.count++
	} else {
		w.events[w.head] = ev
		w.head = (w.head + 1) % maxWebhookEvents
	}
}

func (w *WebhookServer) snapshotEventsLocked() []WebhookEvent {
	out := make([]WebhookEvent, 0, w.count)
	for i := w.count - 1; i >= 0; i-- {
		out = append(out, w.events[(w.head+i)%maxWebhookEvents])
	}
	return out
}

func (w *WebhookServer) Start(port int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.srv != nil {
		return nil
	}
	if port == 0 {
		port = 4040
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("invalid webhook port %d (must be 1..65535)", port)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, maxWebhookBodyBytes+1))
		body := string(raw)
		if len(raw) > maxWebhookBodyBytes {
			body = string(raw[:maxWebhookBodyBytes]) + "\n... [truncated]"
		}
		hdrs := make(map[string]string, len(r.Header))
		for k, v := range r.Header {
			hdrs[k] = strings.Join(v, ", ")
		}
		w.mu.Lock()
		w.seq++
		mock := w.mock
		onEvent := w.onEvent
		var hmacValid *bool
		if mock.HMACSecret != "" {
			hdrName := strings.TrimSpace(mock.HMACHeader)
			if hdrName == "" {
				hdrName = "X-Hub-Signature-256"
			}
			v := verifyWebhookHMAC(mock.HMACSecret, r.Header.Get(hdrName), raw)
			hmacValid = &v
		}
		ev := WebhookEvent{
			ID:        fmt.Sprintf("wh-%d-%d", time.Now().UnixMilli(), w.seq),
			Time:      time.Now().Format("15:04:05"),
			Method:    r.Method,
			Path:      r.URL.RequestURI(),
			Headers:   hdrs,
			Body:      body,
			HMACValid: hmacValid,
		}
		w.appendEventLocked(ev)
		w.mu.Unlock()
		if onEvent != nil {
			onEvent(ev)
		}
		if mock.DelayMs > 0 {
			timer := time.NewTimer(time.Duration(mock.DelayMs) * time.Millisecond)
			select {
			case <-timer.C:
			case <-r.Context().Done():
				timer.Stop()
				return
			}
		}
		for k, v := range mock.Headers {
			if strings.TrimSpace(k) != "" {
				rw.Header().Set(k, v)
			}
		}
		status := mock.Status
		if status < 100 || status > 599 {
			status = http.StatusOK
		}
		if strings.TrimSpace(mock.Body) != "" {
			if rw.Header().Get("Content-Type") == "" {
				rw.Header().Set("Content-Type", "application/json")
			}
			rw.WriteHeader(status)
			_, _ = io.WriteString(rw, mock.Body)
			return
		}
		rw.Header().Set("Content-Type", "application/json")
		rw.WriteHeader(status)
		_, _ = fmt.Fprintf(rw, `{"ok":true,"id":%q}`, ev.ID)
	})

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen webhook %s: %w", addr, err)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	w.srv = srv
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		w.port = tcpAddr.Port
	} else {
		w.port = port
	}
	go func(s *http.Server, l net.Listener) {
		_ = s.Serve(l)
	}(srv, ln)
	return nil
}

func (w *WebhookServer) Stop() {
	w.mu.Lock()
	srv := w.srv
	w.srv = nil
	w.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
}

func (w *WebhookServer) Clear() {
	w.mu.Lock()
	clear(w.events)
	w.head = 0
	w.count = 0
	w.mu.Unlock()
}

func (w *WebhookServer) ListSummaries() []WebhookEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]WebhookEvent, 0, w.count)
	for i := w.count - 1; i >= 0; i-- {
		ev := w.events[(w.head+i)%maxWebhookEvents]
		out = append(out, WebhookEvent{
			ID:        ev.ID,
			Time:      ev.Time,
			Method:    ev.Method,
			Path:      ev.Path,
			HMACValid: ev.HMACValid,
		})
	}
	return out
}

func (w *WebhookServer) GetEvent(id string) (WebhookEvent, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := w.count - 1; i >= 0; i-- {
		ev := w.events[(w.head+i)%maxWebhookEvents]
		if ev.ID == id {
			if ev.Headers != nil {
				hdrs := make(map[string]string, len(ev.Headers))
				for k, v := range ev.Headers {
					hdrs[k] = v
				}
				ev.Headers = hdrs
			}
			return ev, true
		}
	}
	return WebhookEvent{}, false
}

func (w *WebhookServer) Status() (bool, int, []WebhookEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.srv != nil, w.port, w.snapshotEventsLocked()
}

var replayStrippedHeaders = map[string]bool{
	"connection":          true,
	"keep-alive":          true,
	"proxy-authenticate":  true,
	"proxy-authorization": true,
	"te":                  true,
	"trailers":            true,
	"transfer-encoding":   true,
	"upgrade":             true,
	"host":                true,
	"content-length":      true,
	"authorization":       true,
	"cookie":              true,
}

func (w *WebhookServer) Replay(eventID, targetURL string) (Response, error) {
	ev, ok := w.GetEvent(eventID)
	if !ok {
		return Response{}, fmt.Errorf("webhook event %q not found", eventID)
	}
	headers := make(map[string]string, len(ev.Headers))
	for k, v := range ev.Headers {
		if replayStrippedHeaders[strings.ToLower(strings.TrimSpace(k))] {
			continue
		}
		headers[k] = v
	}
	return Send(Request{
		Method:  ev.Method,
		URL:     targetURL,
		Headers: headers,
		Body:    ev.Body,
	})
}
