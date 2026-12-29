package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// RegisterPTYHandlers registers pty.create/attach/detach/write/resize/list/kill RPCs
// and multiplexed pty.stream on srv.
func RegisterPTYHandlers(srv *Server, mux *PTYMux) error {
	if srv == nil || mux == nil {
		return errors.New("server and pty mux are required")
	}
	regs := []struct {
		method string
		fn     HandlerFunc
	}{
		{
			method: "pty.create",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYCreateParams
				if len(raw) > 0 {
					if err := json.Unmarshal(raw, &p); err != nil {
						return nil, fmt.Errorf("invalid pty.create params: %w", err)
					}
				}
				return mux.Create(p)
			},
		},
		{
			method: "pty.attach",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYAttachParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.attach params: %w", err)
				}
				return mux.Attach(p)
			},
		},
		{
			method: "pty.detach",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYAttachParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.detach params: %w", err)
				}
				return mux.Detach(p)
			},
		},
		{
			method: "pty.write",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYWriteParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.write params: %w", err)
				}
				if err := mux.Write(p); err != nil {
					return nil, err
				}
				return map[string]bool{"ok": true}, nil
			},
		},
		{
			method: "pty.resize",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p PTYResizeParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.resize params: %w", err)
				}
				if err := mux.Resize(p); err != nil {
					return nil, err
				}
				return map[string]bool{"ok": true}, nil
			},
		},
		{
			method: "pty.list",
			fn: func(_ context.Context, _ json.RawMessage) (any, error) {
				return mux.List(), nil
			},
		},
		{
			method: "pty.kill",
			fn: func(_ context.Context, raw json.RawMessage) (any, error) {
				var p struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, fmt.Errorf("invalid pty.kill params: %w", err)
				}
				if err := mux.Kill(p.ID); err != nil {
					return nil, err
				}
				return map[string]any{"killed": true, "id": p.ID}, nil
			},
		},
	}
	for _, reg := range regs {
		if err := srv.Register(reg.method, reg.fn); err != nil {
			return err
		}
	}
	return srv.RegisterStream("pty.stream", func(ctx context.Context, raw json.RawMessage, send func(payload any, eof bool) error) error {
		var p PTYAttachParams
		if err := json.Unmarshal(raw, &p); err != nil {
			return fmt.Errorf("invalid pty.stream params: %w", err)
		}
		id := strings.TrimSpace(p.ID)
		subID, snap, ch, err := mux.subscribeOutput(id)
		if err != nil {
			return err
		}
		defer mux.unsubscribeOutput(id, subID)
		if len(snap) > 0 {
			if err := send(PTYDataEvent{ID: id, DataBase64: base64.StdEncoding.EncodeToString(snap)}, false); err != nil {
				return err
			}
		}
		for {
			select {
			case <-ctx.Done():
				return nil
			case chunk, ok := <-ch:
				if !ok {
					ev, _ := mux.ExitEvent(id)
					return send(ev, true)
				}
				if err := send(PTYDataEvent{ID: id, DataBase64: base64.StdEncoding.EncodeToString(chunk)}, false); err != nil {
					return err
				}
			}
		}
	})
}

// CreatePTY starts a detachable PTY session inside dev0d.
func (c *Client) CreatePTY(ctx context.Context, p PTYCreateParams) (PTYSessionInfo, error) {
	var out PTYSessionInfo
	err := c.Call(ctx, "pty.create", p, &out)
	return out, err
}

// AttachPTY attaches to a detachable PTY session inside dev0d and fetches scrollback.
func (c *Client) AttachPTY(ctx context.Context, p PTYAttachParams) (PTYAttachResult, error) {
	var out PTYAttachResult
	err := c.Call(ctx, "pty.attach", p, &out)
	return out, err
}

// DetachPTY detaches from a hosted PTY session without killing it.
func (c *Client) DetachPTY(ctx context.Context, p PTYAttachParams) (PTYSessionInfo, error) {
	var out PTYSessionInfo
	err := c.Call(ctx, "pty.detach", p, &out)
	return out, err
}

// WritePTY sends raw terminal input to a hosted PTY session.
func (c *Client) WritePTY(ctx context.Context, id string, data []byte) error {
	return c.Call(ctx, "pty.write", PTYWriteParams{
		ID:         id,
		DataBase64: base64.StdEncoding.EncodeToString(data),
	}, nil)
}

// ResizePTY updates dimensions for a hosted PTY session.
func (c *Client) ResizePTY(ctx context.Context, id string, cols, rows int) error {
	return c.Call(ctx, "pty.resize", PTYResizeParams{ID: id, Cols: cols, Rows: rows}, nil)
}

// ListPTYs returns all active detachable PTY sessions hosted by dev0d.
func (c *Client) ListPTYs(ctx context.Context) ([]PTYSessionInfo, error) {
	var out []PTYSessionInfo
	err := c.Call(ctx, "pty.list", nil, &out)
	return out, err
}

// KillPTY terminates and removes a hosted PTY session.
func (c *Client) KillPTY(ctx context.Context, id string) error {
	return c.Call(ctx, "pty.kill", map[string]string{"id": id}, nil)
}

// StreamPTY opens a credit-bounded multiplexed IPC v8 `pty.stream` for session id using
// DefaultStreamInitialCredits. Callers must replenish credits via MuxStream.GrantCredits
// while consuming long streams and close both the returned MuxStream and MuxConn when detaching.
func (c *Client) StreamPTY(ctx context.Context, p PTYAttachParams) (*MuxConn, *MuxStream, error) {
	return c.StreamPTYWithCredits(ctx, p, DefaultStreamInitialCredits)
}

// StreamPTYWithCredits opens a multiplexed IPC v8 `pty.stream` with explicit flow-control credits.
func (c *Client) StreamPTYWithCredits(ctx context.Context, p PTYAttachParams, initialCredits int) (*MuxConn, *MuxStream, error) {
	return c.OpenCreditStream(ctx, "pty.stream", p, initialCredits)
}
