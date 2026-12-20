package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dev0hq/dev0/internal/httpclient"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type httpStreamCtrlMsg struct {
	Type    string            `json:"type"` // open | send | close | error | frame
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Data    string            `json:"data,omitempty"`
	Message string            `json:"message,omitempty"`
}

func sendHTTPStreamJSON(conn *application.StreamConn, mu *sync.Mutex, payload any) bool {
	mu.Lock()
	defer mu.Unlock()
	return conn.SendJSON(payload) == nil
}

func (a *App) handleHTTPWebSocketStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()
	var writeMu sync.Mutex

	raw, err := conn.Receive()
	if err != nil || len(raw) < 2 || raw[0] != streamFrameCtrl {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: "expected open control frame", Timestamp: time.Now().Format("15:04:05.000"),
		})
		return
	}
	var openMsg httpStreamCtrlMsg
	if err := json.Unmarshal(raw[1:], &openMsg); err != nil || openMsg.Type != "open" || strings.TrimSpace(openMsg.URL) == "" {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: "invalid WebSocket open request", Timestamp: time.Now().Format("15:04:05.000"),
		})
		return
	}

	ctx, cancel := context.WithCancel(conn.Context())
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	wsConn, err := httpclient.DialWebSocket(dialCtx, openMsg.URL, openMsg.Headers)
	dialCancel()
	if err != nil {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: err.Error(), Timestamp: time.Now().Format("15:04:05.000"),
		})
		return
	}
	defer func() { _ = wsConn.CloseNow() }()

	sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
		Kind: "open", Data: "connected to " + openMsg.URL, Timestamp: time.Now().Format("15:04:05.000"),
	})

	go func() {
		defer cancel()
		for {
			_, data, rerr := wsConn.Read(ctx)
			if rerr != nil {
				if ctx.Err() == nil {
					sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
						Kind: "closed", Data: rerr.Error(), Timestamp: time.Now().Format("15:04:05.000"),
					})
				}
				return
			}
			if !sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
				Kind: "message", Data: string(data), Timestamp: time.Now().Format("15:04:05.000"),
			}) {
				return
			}
		}
	}()

	for {
		frame, rerr := conn.Receive()
		if rerr != nil || len(frame) == 0 {
			cancel()
			return
		}
		if frame[0] != streamFrameCtrl {
			continue
		}
		var ctrl httpStreamCtrlMsg
		if json.Unmarshal(frame[1:], &ctrl) != nil {
			continue
		}
		switch ctrl.Type {
		case "send":
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			werr := wsConn.Write(wctx, websocket.MessageText, []byte(ctrl.Data))
			wcancel()
			if werr != nil {
				sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
					Kind: "error", Data: werr.Error(), Timestamp: time.Now().Format("15:04:05.000"),
				})
				return
			}
			sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
				Kind: "sent", Data: ctrl.Data, Timestamp: time.Now().Format("15:04:05.000"),
			})
		case "close":
			_ = wsConn.Close(websocket.StatusNormalClosure, "client closed")
			cancel()
			return
		}
	}
}

func (a *App) handleHTTPSSEStream(conn *application.StreamConn) {
	defer func() { _ = conn.Close() }()
	var writeMu sync.Mutex

	raw, err := conn.Receive()
	if err != nil || len(raw) < 2 || raw[0] != streamFrameCtrl {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: "expected open control frame", Timestamp: time.Now().Format("15:04:05.000"),
		})
		return
	}
	var openMsg httpStreamCtrlMsg
	if err := json.Unmarshal(raw[1:], &openMsg); err != nil || openMsg.Type != "open" || strings.TrimSpace(openMsg.URL) == "" {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: "invalid SSE open request", Timestamp: time.Now().Format("15:04:05.000"),
		})
		return
	}

	ctx, cancel := context.WithCancel(conn.Context())
	defer cancel()

	go func() {
		for {
			frame, rerr := conn.Receive()
			if rerr != nil || len(frame) == 0 {
				cancel()
				return
			}
			if frame[0] == streamFrameCtrl {
				var ctrl httpStreamCtrlMsg
				if json.Unmarshal(frame[1:], &ctrl) == nil && ctrl.Type == "close" {
					cancel()
					return
				}
			}
		}
	}()

	err = httpclient.StreamSSE(ctx, openMsg.URL, openMsg.Headers, func(f httpclient.StreamFrame) {
		if !sendHTTPStreamJSON(conn, &writeMu, f) {
			cancel()
		}
	})
	if err != nil && ctx.Err() == nil {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "error", Data: err.Error(), Timestamp: time.Now().Format("15:04:05.000"),
		})
	} else {
		sendHTTPStreamJSON(conn, &writeMu, httpclient.StreamFrame{
			Kind: "closed", Data: "stream ended", Timestamp: time.Now().Format("15:04:05.000"),
		})
	}
}
