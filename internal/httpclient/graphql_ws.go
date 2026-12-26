package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	// GraphQLWSSubprotocol is the standard subprotocol for GraphQL over WebSocket.
	GraphQLWSSubprotocol = "graphql-transport-ws"
	graphqlInitTimeout   = 10 * time.Second
)

type graphqlWSMessage struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// FormatGraphQLWSMessage encodes a single graphql-transport-ws protocol message.
func FormatGraphQLWSMessage(msgType, id string, payload any) ([]byte, error) {
	t := strings.TrimSpace(msgType)
	if t == "" {
		return nil, fmt.Errorf("graphql-ws message type is required")
	}
	msg := graphqlWSMessage{
		ID:   strings.TrimSpace(id),
		Type: t,
	}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("marshal graphql-ws payload: %w", err)
		}
		msg.Payload = raw
	}
	return json.Marshal(msg)
}

// ParseGraphQLWSFrame decodes a raw graphql-transport-ws message into a StreamFrame.
func ParseGraphQLWSFrame(raw []byte) (msgType, id string, frame StreamFrame, err error) {
	var msg graphqlWSMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		return "", "", StreamFrame{}, fmt.Errorf("decode graphql-ws frame: %w", err)
	}
	ts := nowStreamTS()
	msgType = strings.TrimSpace(msg.Type)
	id = strings.TrimSpace(msg.ID)
	data := ""
	if len(msg.Payload) > 0 {
		data = string(msg.Payload)
	}
	switch msgType {
	case "connection_ack":
		frame = StreamFrame{Kind: "open", Event: msgType, ID: id, Data: "connection_ack", Timestamp: ts}
	case "next":
		frame = StreamFrame{Kind: "event", Event: "next", ID: id, Data: data, Timestamp: ts}
	case "error":
		frame = StreamFrame{Kind: "error", Event: "error", ID: id, Data: data, Timestamp: ts}
	case "complete":
		frame = StreamFrame{Kind: "closed", Event: "complete", ID: id, Data: "complete", Timestamp: ts}
	case "ping", "pong":
		frame = StreamFrame{Kind: "message", Event: msgType, ID: id, Data: data, Timestamp: ts}
	default:
		frame = StreamFrame{Kind: "message", Event: msgType, ID: id, Data: data, Timestamp: ts}
	}
	return msgType, id, frame, nil
}

// DialGraphQLWS opens an SSRF-guarded WebSocket using the graphql-transport-ws subprotocol,
// sends connection_init, and waits for connection_ack. Reuses realtime.go URL/client helpers.
func DialGraphQLWS(ctx context.Context, rawURL string, headers map[string]string, initPayload map[string]any) (*websocket.Conn, error) {
	u, err := ValidateRealtimeURL(rawURL, true)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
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
		HTTPClient:   newRealtimeHTTPClient(u, 20*time.Second),
		HTTPHeader:   hdr,
		Subprotocols: []string{GraphQLWSSubprotocol},
	}
	conn, resp, err := websocket.Dial(ctx, u.String(), opts)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(maxRealtimeMessageBytes)

	initMsg, err := FormatGraphQLWSMessage("connection_init", "", initPayload)
	if err != nil {
		_ = conn.CloseNow()
		return nil, err
	}
	initCtx, cancel := context.WithTimeout(ctx, graphqlInitTimeout)
	defer cancel()
	if err := conn.Write(initCtx, websocket.MessageText, initMsg); err != nil {
		_ = conn.CloseNow()
		return nil, fmt.Errorf("send connection_init: %w", err)
	}
	for {
		_, data, err := conn.Read(initCtx)
		if err != nil {
			_ = conn.CloseNow()
			return nil, fmt.Errorf("wait for connection_ack: %w", err)
		}
		msgType, _, _, perr := ParseGraphQLWSFrame(data)
		if perr != nil {
			_ = conn.CloseNow()
			return nil, perr
		}
		if msgType == "ping" {
			pong, _ := FormatGraphQLWSMessage("pong", "", nil)
			_ = conn.Write(initCtx, websocket.MessageText, pong)
			continue
		}
		if msgType == "connection_ack" {
			return conn, nil
		}
		_ = conn.CloseNow()
		return nil, fmt.Errorf("expected connection_ack, got %q", msgType)
	}
}

// SubscribeGraphQLWS connects using graphql-transport-ws, sends a subscribe operation,
// and invokes onFrame for every server event until completion or ctx cancellation.
func SubscribeGraphQLWS(
	ctx context.Context,
	rawURL string,
	headers map[string]string,
	initPayload map[string]any,
	query string,
	variables map[string]any,
	operationName string,
	onFrame func(StreamFrame),
) error {
	if strings.TrimSpace(query) == "" {
		return fmt.Errorf("GraphQL subscription query is required")
	}
	conn, err := DialGraphQLWS(ctx, rawURL, headers, initPayload)
	if err != nil {
		return err
	}
	defer func() {
		completeMsg, merr := FormatGraphQLWSMessage("complete", "sub-1", nil)
		if merr == nil {
			cctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = conn.Write(cctx, websocket.MessageText, completeMsg)
			cancel()
		}
		_ = conn.Close(websocket.StatusNormalClosure, "done")
	}()

	if onFrame != nil {
		onFrame(StreamFrame{Kind: "open", Event: "connection_ack", Data: "subscribed", Timestamp: nowStreamTS()})
	}

	payload := map[string]any{"query": query}
	if len(variables) > 0 {
		payload["variables"] = variables
	}
	if op := strings.TrimSpace(operationName); op != "" {
		payload["operationName"] = op
	}
	subMsg, err := FormatGraphQLWSMessage("subscribe", "sub-1", payload)
	if err != nil {
		return err
	}
	if err := conn.Write(ctx, websocket.MessageText, subMsg); err != nil {
		return fmt.Errorf("send subscribe: %w", err)
	}

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return nil
			}
			var closeErr websocket.CloseError
			if errors.As(err, &closeErr) && closeErr.Code == websocket.StatusNormalClosure {
				return nil
			}
			return err
		}
		msgType, _, frame, perr := ParseGraphQLWSFrame(data)
		if perr != nil {
			if onFrame != nil {
				onFrame(StreamFrame{Kind: "error", Event: "decode", Data: perr.Error(), Timestamp: nowStreamTS()})
			}
			continue
		}
		if msgType == "ping" {
			pong, _ := FormatGraphQLWSMessage("pong", "", nil)
			_ = conn.Write(ctx, websocket.MessageText, pong)
			continue
		}
		if msgType == "pong" {
			continue
		}
		if onFrame != nil {
			onFrame(frame)
		}
		if msgType == "complete" {
			return nil
		}
	}
}
