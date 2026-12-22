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

// MuxStream receives chunks for a single multiplexed IPC v4 stream until EOF or close.
type MuxStream struct {
	ID     string
	chunks chan Frame
	cancel func()
}

// Chunks returns the channel of FrameTypeStream frames for this stream.
func (s *MuxStream) Chunks() <-chan Frame { return s.chunks }

// Close cancels this multiplexed stream on the server.
func (s *MuxStream) Close() {
	if s != nil && s.cancel != nil {
		s.cancel()
	}
}

// MuxConn multiplexes concurrent IPC v4 RPC calls and streams over a single persistent connection.
type MuxConn struct {
	conn    net.Conn
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[string]chan Frame
	streams map[string]chan Frame
	seq     atomic.Uint64
	done    chan struct{}
	once    sync.Once
	errMu   sync.Mutex
	err     error
}

// DialMux opens a persistent multiplexed IPC v4 connection to dev0d.
func (c *Client) DialMux(ctx context.Context) (*MuxConn, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	m := &MuxConn{
		conn:    conn,
		pending: make(map[string]chan Frame),
		streams: make(map[string]chan Frame),
		done:    make(chan struct{}),
	}
	go m.readLoop()
	return m, nil
}

func (m *MuxConn) readLoop() {
	defer close(m.done)
	defer func() {
		m.mu.Lock()
		for id, ch := range m.pending {
			close(ch)
			delete(m.pending, id)
		}
		for sid, ch := range m.streams {
			close(ch)
			delete(m.streams, sid)
		}
		m.mu.Unlock()
	}()
	for {
		f, err := DecodeFrame(m.conn)
		if err != nil {
			m.errMu.Lock()
			m.err = err
			m.errMu.Unlock()
			return
		}
		switch f.Type {
		case FrameTypeResponse:
			m.mu.Lock()
			ch := m.pending[f.ID]
			delete(m.pending, f.ID)
			m.mu.Unlock()
			if ch != nil {
				ch <- f
				close(ch)
			}
		case FrameTypeStream:
			m.mu.Lock()
			ch := m.streams[f.StreamID]
			if f.EOF {
				delete(m.streams, f.StreamID)
			}
			m.mu.Unlock()
			if ch != nil {
				ch <- f
				if f.EOF {
					close(ch)
				}
			}
		}
	}
}

// Close shuts down the multiplexed IPC v4 connection.
func (m *MuxConn) Close() error {
	var err error
	m.once.Do(func() {
		err = m.conn.Close()
	})
	<-m.done
	return err
}

// Call executes a unary RPC over the persistent multiplexed connection.
func (m *MuxConn) Call(ctx context.Context, method string, params any, out any) error {
	reqID := fmt.Sprintf("mux-%d", m.seq.Add(1))
	req, err := NewRequest(reqID, method, params)
	if err != nil {
		return err
	}
	ch := make(chan Frame, 1)
	m.mu.Lock()
	m.pending[reqID] = ch
	m.mu.Unlock()

	m.writeMu.Lock()
	wErr := EncodeFrame(m.conn, req)
	m.writeMu.Unlock()
	if wErr != nil {
		m.mu.Lock()
		delete(m.pending, reqID)
		m.mu.Unlock()
		return wErr
	}

	select {
	case <-ctx.Done():
		m.mu.Lock()
		delete(m.pending, reqID)
		m.mu.Unlock()
		return ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			m.errMu.Lock()
			rErr := m.err
			m.errMu.Unlock()
			if rErr != nil {
				return rErr
			}
			return fmt.Errorf("%w: connection closed", ErrInvalidFrame)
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

// OpenStream opens a multiplexed IPC v4 stream over m concurrently with other streams/calls.
func (m *MuxConn) OpenStream(ctx context.Context, method string, params any) (*MuxStream, error) {
	streamID := fmt.Sprintf("st-%d", m.seq.Add(1))
	ch := make(chan Frame, defaultSubscriberBuffer)
	m.mu.Lock()
	m.streams[streamID] = ch
	m.mu.Unlock()

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			m.mu.Lock()
			delete(m.streams, streamID)
			m.mu.Unlock()
			return nil, err
		}
		rawParams = b
	}
	var ack struct {
		StreamID string `json:"streamId"`
	}
	if err := m.Call(ctx, "stream.open", map[string]any{
		"streamId": streamID,
		"method":   method,
		"params":   rawParams,
	}, &ack); err != nil {
		m.mu.Lock()
		delete(m.streams, streamID)
		m.mu.Unlock()
		close(ch)
		return nil, err
	}
	return &MuxStream{
		ID:     streamID,
		chunks: ch,
		cancel: func() {
			cCtx, cancel := context.WithTimeout(context.Background(), DefaultDialTimeout)
			defer cancel()
			_ = m.Call(cCtx, "stream.close", map[string]string{"streamId": streamID}, nil)
		},
	}, nil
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
