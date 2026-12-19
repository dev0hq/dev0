package httpclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// Response captures status, headers, timing, and pretty-printed body.
type Response struct {
	Status     int               `json:"status"`
	StatusText string            `json:"statusText"`
	DurationMs int64             `json:"durationMs"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

// Send executes an HTTP request (allows local self-signed certs for *.test domains).
func Send(req Request) (Response, error) {
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}
	target := strings.TrimSpace(req.URL)
	parsedURL, err := url.Parse(target)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return Response{}, fmt.Errorf("URL must be a valid http:// or https:// URL")
	}
	httpReq, err := http.NewRequest(method, target, strings.NewReader(req.Body))
	if err != nil {
		return Response{}, err
	}
	for k, v := range req.Headers {
		if strings.TrimSpace(k) != "" {
			httpReq.Header.Set(k, v)
		}
	}

	client := verifiedHTTPClient
	if isLocalURL(parsedURL) {
		client = localInsecureHTTPClient
	}
	start := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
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
		DurationMs: time.Since(start).Milliseconds(),
		Headers:    hdrs,
		Body:       body,
	}, nil
}

// WebhookEvent records one captured inbound HTTP callback.
type WebhookEvent struct {
	ID      string            `json:"id"`
	Time    string            `json:"time"`
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// WebhookServer listens on loopback (127.0.0.1:<port>) to capture and replay webhooks.
type WebhookServer struct {
	mu     sync.Mutex
	srv    *http.Server
	port   int
	events []WebhookEvent
	head   int
	count  int
	seq    int
}

func NewWebhookServer() *WebhookServer {
	return &WebhookServer{events: make([]WebhookEvent, maxWebhookEvents)}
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
		ev := WebhookEvent{
			ID:      fmt.Sprintf("wh-%d", w.seq),
			Time:    time.Now().Format("15:04:05"),
			Method:  r.Method,
			Path:    r.URL.RequestURI(),
			Headers: hdrs,
			Body:    body,
		}
		w.appendEventLocked(ev)
		w.mu.Unlock()
		rw.Header().Set("Content-Type", "application/json")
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
			ID:     ev.ID,
			Time:   ev.Time,
			Method: ev.Method,
			Path:   ev.Path,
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
