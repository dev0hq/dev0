package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Client is a reattachable IPC Protocol v4 client with bounded dial timeouts.
type Client struct {
	Endpoint    string
	DialTimeout time.Duration
	seq         atomic.Uint64
}

// NewClient returns a Client targeting endpoint with the given dial timeout
// (defaults to DefaultDialTimeout when <= 0).
func NewClient(endpoint string, dialTimeout time.Duration) *Client {
	if dialTimeout <= 0 {
		dialTimeout = DefaultDialTimeout
	}
	return &Client{
		Endpoint:    endpoint,
		DialTimeout: dialTimeout,
	}
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	endpoint := c.Endpoint
	if endpoint == "" {
		var err error
		endpoint, err = DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	timeout := c.DialTimeout
	if timeout <= 0 {
		timeout = DefaultDialTimeout
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return Dial(dialCtx, endpoint)
}

func (c *Client) nextID() string {
	return fmt.Sprintf("req-%d", c.seq.Add(1))
}

// Call executes a single unary RPC against the daemon and unmarshals the JSON result into out.
// Each Call establishes a bounded connection so clients reattach cleanly after daemon restarts.
func (c *Client) Call(ctx context.Context, method string, params any, out any) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()

	reqID := c.nextID()
	req, err := NewRequest(reqID, method, params)
	if err != nil {
		return err
	}
	if err := EncodeFrame(conn, req); err != nil {
		return err
	}
	for {
		resp, err := DecodeFrame(conn)
		if err != nil {
			return err
		}
		if resp.Type == FrameTypeEvent {
			continue
		}
		if resp.Type != FrameTypeResponse || resp.ID != reqID {
			return fmt.Errorf("%w: unexpected response frame %q id=%q", ErrInvalidFrame, resp.Type, resp.ID)
		}
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	}
}

// Ping verifies daemon reachability.
func (c *Client) Ping(ctx context.Context) error {
	var res struct {
		Pong bool `json:"pong"`
	}
	if err := c.Call(ctx, "ping", nil, &res); err != nil {
		return err
	}
	if !res.Pong {
		return fmt.Errorf("%w: unexpected ping reply", ErrInvalidFrame)
	}
	return nil
}

// Status queries the daemon's live StatusInfo snapshot.
func (c *Client) Status(ctx context.Context) (StatusInfo, error) {
	var info StatusInfo
	err := c.Call(ctx, "status", nil, &info)
	return info, err
}

// Hello performs an IPC Protocol v4 capability and upgrade-handoff handshake with dev0d.
func (c *Client) Hello(ctx context.Context, params HelloParams) (HelloResult, error) {
	if params.ClientProtocol == 0 {
		params.ClientProtocol = ProtocolVersion
	}
	var out HelloResult
	err := c.Call(ctx, "hello", params, &out)
	return out, err
}

// CheckUpgradeHandoff queries dev0d via IPC v4 hello to detect binary version skew.
func (c *Client) CheckUpgradeHandoff(ctx context.Context, expectedVersion string) (HelloResult, error) {
	return c.Hello(ctx, HelloParams{
		ClientVersion:   expectedVersion,
		ClientProtocol:  ProtocolVersion,
		ExpectedVersion: expectedVersion,
	})
}

// Subscription represents an active streaming event subscription from dev0d.
type Subscription struct {
	conn   net.Conn
	events chan Frame
	done   chan struct{}
	once   sync.Once
	errMu  sync.Mutex
	err    error
}

// Events returns the channel receiving daemon event frames until closed.
func (s *Subscription) Events() <-chan Frame { return s.events }

// Err returns the terminal error (if any) once Events is closed.
func (s *Subscription) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.err
}

// Close cancels the subscription and closes its underlying IPC connection.
func (s *Subscription) Close() error {
	var err error
	s.once.Do(func() {
		err = s.conn.Close()
	})
	<-s.done
	return err
}

// Subscribe opens a streaming event subscription for the given topic list (empty subscribes to all).
func (c *Client) Subscribe(ctx context.Context, topics []string) (*Subscription, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	reqID := c.nextID()
	req, err := NewRequest(reqID, "subscribe", map[string]any{"topics": topics})
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := EncodeFrame(conn, req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	resp, err := DecodeFrame(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if resp.Type != FrameTypeResponse || resp.ID != reqID {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: expected subscribe ack", ErrInvalidFrame)
	}
	if resp.Error != nil {
		_ = conn.Close()
		return nil, resp.Error
	}
	_ = conn.SetDeadline(time.Time{})

	sub := &Subscription{
		conn:   conn,
		events: make(chan Frame, defaultSubscriberBuffer),
		done:   make(chan struct{}),
	}
	go func() {
		defer close(sub.done)
		defer close(sub.events)
		cancelStop := make(chan struct{})
		defer close(cancelStop)
		go func() {
			select {
			case <-ctx.Done():
				_ = conn.Close()
			case <-cancelStop:
			}
		}()
		for {
			f, rErr := DecodeFrame(conn)
			if rErr != nil {
				sub.errMu.Lock()
				sub.err = rErr
				sub.errMu.Unlock()
				return
			}
			if f.Type != FrameTypeEvent {
				continue
			}
			select {
			case sub.events <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	return sub, nil
}
