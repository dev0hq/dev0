package mailpit

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// LiveEvent represents one Mailpit inbox update notification delivered via WS, SSE, or polling fallback.
type LiveEvent struct {
	Type      string `json:"type"`
	Source    string `json:"source"` // ws | sse | poll
	Unread    int    `json:"unread"`
	Total     int    `json:"total"`
	Timestamp string `json:"timestamp"`
}

const (
	defaultEventPollInterval = 4 * time.Second
	wsReconnectMinBackoff    = 250 * time.Millisecond
	wsReconnectMaxBackoff    = 4 * time.Second
	wsMaxReconnectAttempts   = 5
	sseHeaderTimeout         = 5 * time.Second
)

func makeWSURL(base string) (string, error) {
	u, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	default:
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/events"
	u.RawQuery = ""
	return u.String(), nil
}

// StreamEvents listens for live Mailpit updates via WebSocket (/api/events) with bounded
// backoff reconnect on drops, falling back to SSE (/api/events with Accept: text/event-stream)
// and then bounded polling (4s) until ctx is cancelled.
func StreamEvents(ctx context.Context, baseURL string, pollInterval time.Duration, onEvent func(LiveEvent)) error {
	base, err := validateBaseURL(baseURL)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if pollInterval <= 0 {
		pollInterval = defaultEventPollInterval
	}

	// 1. Try Mailpit's native WebSocket endpoint (/api/events) with reconnect backoff after a drop.
	if wsErr := streamWebSocketWithReconnect(ctx, base, onEvent); wsErr == nil || ctx.Err() != nil {
		return nil
	}

	// 2. Try SSE fallback (/api/events with text/event-stream).
	if sseErr := streamSSE(ctx, base, onEvent); sseErr == nil || ctx.Err() != nil {
		return nil
	}

	// 3. Clean polling fallback checking message counts.
	return pollEvents(ctx, base, pollInterval, onEvent)
}

func streamWebSocketWithReconnect(ctx context.Context, base string, onEvent func(LiveEvent)) error {
	backoff := wsReconnectMinBackoff
	connectedOnce := false
	failures := 0
	for {
		gotEvent, err := streamWebSocket(ctx, base, onEvent)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			return nil
		}
		if !connectedOnce && !gotEvent {
			// Initial dial/upgrade failed (e.g. server lacks WS): fall back to SSE immediately.
			return err
		}
		connectedOnce = true
		if gotEvent {
			backoff = wsReconnectMinBackoff
			failures = 0
		} else {
			failures++
			if failures >= wsMaxReconnectAttempts {
				return err
			}
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		backoff *= 2
		if backoff > wsReconnectMaxBackoff {
			backoff = wsReconnectMaxBackoff
		}
	}
}

func streamWebSocket(ctx context.Context, base string, onEvent func(LiveEvent)) (bool, error) {
	wsURL, err := makeWSURL(base)
	if err != nil {
		return false, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, nil)
	cancel()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "closing") }()
	conn.SetReadLimit(256 << 10)

	gotEvent := false
	for {
		_, data, rerr := conn.Read(ctx)
		if rerr != nil {
			if ctx.Err() != nil {
				return gotEvent, nil
			}
			return gotEvent, rerr
		}
		gotEvent = true
		var ev struct {
			Type string `json:"Type"`
		}
		evType := "update"
		if json.Unmarshal(data, &ev) == nil && ev.Type != "" {
			evType = ev.Type
		}
		if onEvent != nil {
			onEvent(LiveEvent{
				Type:      evType,
				Source:    "ws",
				Timestamp: time.Now().UTC().Format(time.RFC3339),
			})
		}
	}
}

func streamSSE(ctx context.Context, base string, onEvent func(LiveEvent)) error {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, base+"/api/events", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	sseClient := &http.Client{
		Transport: &http.Transport{
			ResponseHeaderTimeout: sseHeaderTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := sseClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || !strings.Contains(ct, "text/event-stream") {
		return fmt.Errorf("SSE unavailable (HTTP %d, content-type %q)", resp.StatusCode, ct)
	}
	// Stream SSE uncapped (bounded per-line buffer so long-lived streams never silently stop at 4 MiB).
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	var eventName string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "event:") {
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if strings.HasPrefix(line, "data:") {
			evType := eventName
			if evType == "" {
				evType = "update"
			}
			eventName = ""
			if onEvent != nil {
				onEvent(LiveEvent{
					Type:      evType,
					Source:    "sse",
					Timestamp: time.Now().UTC().Format(time.RFC3339),
				})
			}
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return fmt.Errorf("SSE stream closed")
}

func pollEvents(ctx context.Context, base string, interval time.Duration, onEvent func(LiveEvent)) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastTotal := -1
	lastUnread := -1
	for {
		page, err := SearchMessages(base, "", 0, 1)
		if err == nil {
			if lastTotal >= 0 && (page.Total != lastTotal || page.Unread != lastUnread) {
				if onEvent != nil {
					onEvent(LiveEvent{
						Type:      "poll-change",
						Source:    "poll",
						Unread:    page.Unread,
						Total:     page.Total,
						Timestamp: time.Now().UTC().Format(time.RFC3339),
					})
				}
			}
			lastTotal = page.Total
			lastUnread = page.Unread
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
