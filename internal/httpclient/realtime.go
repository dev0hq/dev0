package httpclient

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/dev0hq/dev0/internal/netguard"
)

const (
	maxRealtimeMessageBytes = 256 << 10 // 256 KiB per WS frame / SSE event
)

// StreamFrame represents one event emitted over WebSocket or SSE.
type StreamFrame struct {
	Kind      string `json:"kind"` // open | message | sent | event | error | closed
	Event     string `json:"event,omitempty"`
	ID        string `json:"id,omitempty"`
	Data      string `json:"data,omitempty"`
	Timestamp string `json:"timestamp"`
}

func nowStreamTS() string {
	return time.Now().Format("15:04:05.000")
}

// ValidateRealtimeURL validates HTTP/HTTPS (and WS/WSS when allowWS) target URLs.
// Explicit loopback / *.test hosts are allowed; external hosts stay subject to netguard SSRF dialing.
func ValidateRealtimeURL(rawURL string, allowWS bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return nil, fmt.Errorf("target URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid URL: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https":
	case "ws", "wss":
		if !allowWS {
			return nil, fmt.Errorf("scheme %q is not supported for SSE (use http or https)", u.Scheme)
		}
	default:
		if allowWS {
			return nil, fmt.Errorf("unsupported URL scheme %q (use ws, wss, http, or https)", u.Scheme)
		}
		return nil, fmt.Errorf("unsupported URL scheme %q (use http or https)", u.Scheme)
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, fmt.Errorf("URL host is required")
	}
	return u, nil
}

// newLocalAwareDialContext keeps netguard SSRF guards strict for non-local hosts,
// permits explicit loopback hosts (localhost/127.0.0.1/::1), and allows *.test hosts
// strictly when every resolved IP address is loopback (preventing DNS rebinding).
func newLocalAwareDialContext(host string, timeout, keepAlive time.Duration) func(context.Context, string, string) (net.Conn, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	dialBase := netguard.NewDialContext(timeout, keepAlive, netguard.IsLoopbackHost(h))
	if !strings.HasSuffix(h, ".test") || netguard.IsLoopbackHost(h) {
		return dialBase
	}
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: keepAlive}
	return func(dctx context.Context, network, addr string) (net.Conn, error) {
		addrHost, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(addrHost)), ".test") {
			return dialBase(dctx, network, addr)
		}
		ips, err := net.DefaultResolver.LookupIPAddr(dctx, addrHost)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("no IP addresses resolved for %s", addrHost)
		}
		for _, ipAddr := range ips {
			if ipAddr.IP == nil || !ipAddr.IP.IsLoopback() {
				return nil, fmt.Errorf("refusing non-loopback IP %s for *.test host %s", ipAddr.IP, addrHost)
			}
		}
		var lastErr error
		for _, ipAddr := range ips {
			conn, dialErr := dialer.DialContext(dctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

func newRealtimeHTTPClient(u *url.URL, timeout time.Duration) *http.Client {
	local := isLocalURL(u)
	tr := &http.Transport{
		DialContext:         newLocalAwareDialContext(u.Hostname(), 15*time.Second, 30*time.Second),
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	if local {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("stopped after 5 redirects")
			}
			if local && !isLocalURL(req.URL) {
				return fmt.Errorf("refusing redirect from local client to non-local host %q", req.URL.Hostname())
			}
			return nil
		},
	}
}

// DialWebSocket opens a bounded, SSRF-guarded WebSocket connection.
func DialWebSocket(ctx context.Context, rawURL string, headers map[string]string) (*websocket.Conn, error) {
	u, err := ValidateRealtimeURL(rawURL, true)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	hdr := make(http.Header)
	for k, v := range headers {
		ck := strings.TrimSpace(k)
		if ck == "" || strings.ContainsAny(ck, "\r\n") || strings.ContainsAny(v, "\r\n") {
			continue
		}
		hdr.Set(ck, v)
	}
	opts := &websocket.DialOptions{
		HTTPClient: newRealtimeHTTPClient(u, 20*time.Second),
		HTTPHeader: hdr,
	}
	conn, resp, err := websocket.Dial(ctx, u.String(), opts)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxRealtimeMessageBytes)
	return conn, nil
}

// StreamSSE connects to an HTTP/HTTPS Server-Sent Events endpoint and invokes onEvent for each parsed event.
func StreamSSE(ctx context.Context, rawURL string, headers map[string]string, onEvent func(StreamFrame)) error {
	u, err := ValidateRealtimeURL(rawURL, false)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	for k, v := range headers {
		ck := strings.TrimSpace(k)
		if ck == "" || strings.ContainsAny(ck, "\r\n") || strings.ContainsAny(v, "\r\n") {
			continue
		}
		req.Header.Set(ck, v)
	}
	// Timeout 0 allows long-lived streaming until ctx is cancelled.
	client := newRealtimeHTTPClient(u, 0)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("SSE endpoint returned HTTP %d %s", resp.StatusCode, resp.Status)
	}
	if onEvent != nil {
		onEvent(StreamFrame{Kind: "open", Data: fmt.Sprintf("connected (%s)", resp.Status), Timestamp: nowStreamTS()})
	}

	br := bufio.NewReaderSize(resp.Body, 64<<10)
	var (
		eventName string
		eventID   string
		dataBuf   strings.Builder
	)
	flush := func() {
		if dataBuf.Len() == 0 && eventName == "" && eventID == "" {
			return
		}
		if onEvent != nil {
			onEvent(StreamFrame{
				Kind:      "event",
				Event:     eventName,
				ID:        eventID,
				Data:      dataBuf.String(),
				Timestamp: nowStreamTS(),
			})
		}
		eventName = ""
		eventID = ""
		dataBuf.Reset()
	}

	readSSELine := func() (string, error) {
		var lineBuf []byte
		for {
			frag, err := br.ReadSlice('\n')
			if len(lineBuf)+len(frag) > maxRealtimeMessageBytes {
				return "", fmt.Errorf("SSE line exceeds %d byte cap", maxRealtimeMessageBytes)
			}
			if err == nil {
				if len(lineBuf) == 0 {
					return string(frag), nil
				}
				lineBuf = append(lineBuf, frag...)
				return string(lineBuf), nil
			}
			if errors.Is(err, bufio.ErrBufferFull) {
				lineBuf = append(lineBuf, frag...)
				continue
			}
			lineBuf = append(lineBuf, frag...)
			return string(lineBuf), err
		}
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		line, rerr := readSSELine()
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			if line == "" {
				flush()
			} else if strings.HasPrefix(line, ":") {
				// SSE comment / heartbeat
			} else if strings.HasPrefix(line, "event:") {
				eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			} else if strings.HasPrefix(line, "id:") {
				eventID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
			} else if strings.HasPrefix(line, "data:") {
				val := strings.TrimPrefix(line, "data:")
				val = strings.TrimPrefix(val, " ")
				if dataBuf.Len()+len(val)+1 <= maxRealtimeMessageBytes {
					if dataBuf.Len() > 0 {
						dataBuf.WriteByte('\n')
					}
					dataBuf.WriteString(val)
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				flush()
				return nil
			}
			if ctx.Err() != nil {
				return nil
			}
			return rerr
		}
	}
}
