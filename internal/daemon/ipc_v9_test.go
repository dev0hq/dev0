package daemon

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIPCv9NegotiationMandatoryCreditsAndUnifiedMCP(t *testing.T) {
	if ProtocolVersion != 11 || MinProtocolVersion != 10 {
		t.Fatalf("unexpected IPC v11 constants: ProtocolVersion=%d MinProtocolVersion=%d", ProtocolVersion, MinProtocolVersion)
	}

	// Retired versions (v9 and older) fail with upgrade-via-v11.x hint.
	for _, old := range []int{9, 8, 7, 6, 5, 4, 0 - 1} {
		_, err := NegotiateProtocolVersion(old)
		if err == nil {
			t.Fatalf("expected version %d rejected", old)
		}
		if old > 0 && !strings.Contains(strings.ToLower(err.Error()), "upgrade via dev0 v11.x") {
			t.Fatalf("expected upgrade-via-v11.x hint for v%d, got %v", old, err)
		}
	}
	for _, okVer := range []int{10, 11} {
		got, err := NegotiateProtocolVersion(okVer)
		if err != nil || got != okVer {
			t.Fatalf("expected v%d accepted, got=%d err=%v", okVer, got, err)
		}
	}

	ep := testEndpoint(t, "v9full")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "12.0.0-test", Endpoint: ep})
	backend := &stubMCPBackend{}
	hub := NewMCPHubV3(MCPHubV3Config{
		Owned:   true,
		Mode:    MCPModeReadOnly,
		Backend: backend,
	})
	if err := RegisterIPCv9Handlers(srv, IPCv9Deps{MCP: hub}); err != nil {
		t.Fatal(err)
	}

	// Register a stream producer emitting more chunks than DefaultStreamInitialCredits.
	var sent atomic.Int32
	if err := srv.RegisterStream("mandatory.credit.stream", func(ctx context.Context, _ json.RawMessage, send func(any, bool) error) error {
		for i := 1; i <= DefaultStreamInitialCredits+2; i++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err := send(map[string]int{"i": i}, false); err != nil {
				return err
			}
			sent.Add(1)
		}
		return send(nil, true)
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	client := NewClient(ep, time.Second)
	var st IPCv9Status
	if err := client.Call(ctx, "ipc.v9.status", nil, &st); err != nil {
		t.Fatalf("ipc.v9.status: %v", err)
	}
	if st.ProtocolVersion != 11 || st.MinProtocolVersion != 10 || !st.MandatoryStreamCredits || !st.LegacyMCPEventsRetired {
		t.Fatalf("unexpected ipc.v9.status: %+v", st)
	}

	// Raw stream.open WITHOUT initialCredits must still get default credits and pause at DefaultStreamInitialCredits.
	rawConn, err := Dial(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawConn.Close() }()
	openReq, _ := NewRequest("op-v9", "stream.open", map[string]any{
		"streamId": "st-mandatory",
		"method":   "mandatory.credit.stream",
	})
	if err := EncodeFrame(rawConn, openReq); err != nil {
		t.Fatal(err)
	}
	ack, err := DecodeFrame(rawConn)
	if err != nil || ack.Error != nil {
		t.Fatalf("stream.open ack failed: %+v err=%v", ack, err)
	}
	var ackBody struct {
		Credits int `json:"credits"`
	}
	if err := json.Unmarshal(ack.Result, &ackBody); err != nil || ackBody.Credits != DefaultStreamInitialCredits {
		t.Fatalf("expected mandatory default credits=%d in ack, got=%s err=%v", DefaultStreamInitialCredits, string(ack.Result), err)
	}

	// Negative initialCredits must be rejected.
	negReq, _ := NewRequest("op-neg", "stream.open", map[string]any{
		"streamId":       "st-neg",
		"method":         "mandatory.credit.stream",
		"initialCredits": -5,
	})
	if err := EncodeFrame(rawConn, negReq); err != nil {
		t.Fatal(err)
	}
	// Drain stream frames until response op-neg arrives.
	_ = rawConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	gotNegErr := false
	for range DefaultStreamInitialCredits + 10 {
		fr, err := DecodeFrame(rawConn)
		if err != nil {
			t.Fatalf("waiting for negative credits error: %v", err)
		}
		if fr.Type == FrameTypeResponse && fr.ID == "op-neg" {
			if fr.Error == nil || fr.Error.Code != ErrCodeInvalidParams {
				t.Fatalf("expected INVALID_PARAMS for negative credits, got %+v", fr)
			}
			gotNegErr = true
			break
		}
	}
	if !gotNegErr {
		t.Fatal("did not receive response for negative initialCredits")
	}
	time.Sleep(50 * time.Millisecond)
	if got := sent.Load(); got != DefaultStreamInitialCredits {
		t.Fatalf("expected producer paused at %d chunks under mandatory credits, got %d", DefaultStreamInitialCredits, got)
	}

	// Unified Streamable HTTP negotiates 2025-06-18 (default) and 2025-03-26, and retires /mcp/events with 410 Gone.
	hubSt, token, err := hub.Start(MCPModeReadOnly, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hub.Stop() }()

	var hubV5 MCPHubV5Status
	if err := client.Call(ctx, "mcp.hub.v5.status", nil, &hubV5); err != nil || !hubV5.LegacyEventsRetired {
		t.Fatalf("mcp.hub.v5.status got=%+v err=%v", hubV5, err)
	}

	for _, tc := range []struct {
		reqVer  string
		wantVer string
	}{
		{"2025-06-18", MCPProtocolVersionV5},
		{"2025-03-26", MCPProtocolVersionV4},
		{"2024-11-05", MCPProtocolVersionLegacy},
		{"", MCPProtocolVersionV5},
	} {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + tc.reqVer + `"}}`
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, hubSt.URL, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), tc.wantVer) {
			t.Fatalf("initialize(%q): status=%d body=%s want=%q", tc.reqVer, resp.StatusCode, string(raw), tc.wantVer)
		}
	}

	goneReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, hubSt.URL+"/events", nil)
	goneReq.Header.Set("Authorization", "Bearer "+token)
	goneResp, err := http.DefaultClient.Do(goneReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = goneResp.Body.Close()
	if goneResp.StatusCode != http.StatusGone {
		t.Fatalf("expected 410 Gone for /mcp/events, got %d", goneResp.StatusCode)
	}
}

func TestStreamCleanupPreservesReplacedStream(t *testing.T) {
	ep := testEndpoint(t, "stream-replace")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ServerConfig{Version: "10.0.0-test", Endpoint: ep})
	oldExited := make(chan struct{})
	var callNum atomic.Int32
	if err := srv.RegisterStream("replace.test", func(ctx context.Context, _ json.RawMessage, send func(any, bool) error) error {
		n := callNum.Add(1)
		if n == 1 {
			<-ctx.Done()
			close(oldExited)
			return ctx.Err()
		}
		<-ctx.Done()
		return send(nil, true)
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	rawConn, err := Dial(ctx, ep)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rawConn.Close() }()
	_ = rawConn.SetDeadline(time.Now().Add(3 * time.Second))

	sendOpen := func(reqID, streamID string) Frame {
		req, _ := NewRequest(reqID, "stream.open", map[string]any{
			"streamId":       streamID,
			"method":         "replace.test",
			"initialCredits": 2,
		})
		if err := EncodeFrame(rawConn, req); err != nil {
			t.Fatal(err)
		}
		for {
			fr, err := DecodeFrame(rawConn)
			if err != nil {
				t.Fatal(err)
			}
			if fr.Type == FrameTypeResponse && fr.ID == reqID {
				return fr
			}
		}
	}

	if ack1 := sendOpen("r1", "dup-s"); ack1.Error != nil {
		t.Fatalf("open 1 failed: %+v", ack1.Error)
	}
	if ack2 := sendOpen("r2", "dup-s"); ack2.Error != nil {
		t.Fatalf("open 2 failed: %+v", ack2.Error)
	}
	select {
	case <-oldExited:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for replaced stream 1 to exit")
	}
	// Give old goroutine defer cleanupStream a moment to run.
	time.Sleep(50 * time.Millisecond)

	// New stream dup-s must still be registered for credit grants and close.
	credReq, _ := NewRequest("r3", "stream.credit", map[string]any{
		"streamId": "dup-s",
		"credits":  1,
	})
	if err := EncodeFrame(rawConn, credReq); err != nil {
		t.Fatal(err)
	}
	var credResp Frame
	for {
		fr, err := DecodeFrame(rawConn)
		if err != nil {
			t.Fatal(err)
		}
		if fr.Type == FrameTypeResponse && fr.ID == "r3" {
			credResp = fr
			break
		}
	}
	if credResp.Error != nil {
		t.Fatalf("expected replaced stream dup-s still registered after old cleanup, got %+v", credResp.Error)
	}

	closeReq, _ := NewRequest("r4", "stream.close", map[string]any{"streamId": "dup-s"})
	if err := EncodeFrame(rawConn, closeReq); err != nil {
		t.Fatal(err)
	}
	var closeResp Frame
	for {
		fr, err := DecodeFrame(rawConn)
		if err != nil {
			t.Fatal(err)
		}
		if fr.Type == FrameTypeResponse && fr.ID == "r4" {
			closeResp = fr
			break
		}
	}
	if closeResp.Error != nil || !strings.Contains(string(closeResp.Result), `"closed":true`) {
		t.Fatalf("expected stream.close closed=true for replacement stream, got %+v", closeResp)
	}
}
