package httpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestGraphQLWSSubscriptionRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			Subprotocols: []string{GraphQLWSSubprotocol},
		})
		if err != nil {
			t.Errorf("accept ws: %v", err)
			return
		}
		defer func() { _ = conn.CloseNow() }()

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		// 1. Expect connection_init
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		mt, _, _, err := ParseGraphQLWSFrame(data)
		if err != nil || mt != "connection_init" {
			t.Errorf("expected connection_init, got %q err=%v", mt, err)
			return
		}
		// 2. Send ping then connection_ack
		ping, _ := FormatGraphQLWSMessage("ping", "", nil)
		_ = conn.Write(ctx, websocket.MessageText, ping)
		_, _, _ = conn.Read(ctx) // pong
		ack, _ := FormatGraphQLWSMessage("connection_ack", "", nil)
		_ = conn.Write(ctx, websocket.MessageText, ack)

		// 3. Expect subscribe
		_, data, err = conn.Read(ctx)
		if err != nil {
			return
		}
		mt, id, _, err := ParseGraphQLWSFrame(data)
		if err != nil || mt != "subscribe" {
			t.Errorf("expected subscribe, got %q err=%v", mt, err)
			return
		}

		// 4. Stream next and complete
		next, _ := FormatGraphQLWSMessage("next", id, map[string]any{"data": map[string]any{"tick": 1}})
		_ = conn.Write(ctx, websocket.MessageText, next)
		done, _ := FormatGraphQLWSMessage("complete", id, nil)
		_ = conn.Write(ctx, websocket.MessageText, done)
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var frames []StreamFrame
	err := SubscribeGraphQLWS(ctx, wsURL, nil, map[string]any{"client": "dev0"}, "subscription { tick }", nil, "", func(f StreamFrame) {
		frames = append(frames, f)
	})
	if err != nil {
		t.Fatalf("SubscribeGraphQLWS: %v", err)
	}
	if len(frames) != 3 {
		t.Fatalf("expected 3 frames (open, next, complete), got %d: %+v", len(frames), frames)
	}
	if frames[0].Kind != "open" || frames[1].Event != "next" || !strings.Contains(frames[1].Data, `"tick":1`) || frames[2].Event != "complete" {
		t.Fatalf("unexpected frames: %+v", frames)
	}
}
