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

const defaultStreamBackpressureTimeout = 250 * time.Millisecond

var errSlowStream = fmt.Errorf("%s: stream consumer buffer full", ErrCodeSlowClient)

type muxStreamEntry struct {
	ch     chan Frame
	done   chan struct{}
	closed bool
	errMu  sync.Mutex
	err    error
}

func (e *muxStreamEntry) setErr(err error) {
	if err == nil {
		return
	}
	e.errMu.Lock()
	if e.err == nil {
		e.err = err
	}
	e.errMu.Unlock()
}

func (e *muxStreamEntry) getErr() error {
	e.errMu.Lock()
	defer e.errMu.Unlock()
	return e.err
}

// MuxStream receives chunks for a single multiplexed IPC v8 stream until EOF or close.
type MuxStream struct {
	ID      string
	entry   *muxStreamEntry
	chunks  chan Frame
	cancel  func()
	credits func(ctx context.Context, n int) (int, error)
	once    sync.Once
}

// GrantCredits replenishes per-stream IPC v8 flow-control credits for this stream.
func (s *MuxStream) GrantCredits(ctx context.Context, n int) (int, error) {
	if s == nil || s.credits == nil {
		return 0, ErrStreamClosed
	}
	return s.credits(ctx, n)
}

// Chunks returns the channel of FrameTypeStream frames for this stream.
func (s *MuxStream) Chunks() <-chan Frame { return s.chunks }

// Err returns the terminal error (if any) once the stream closes (e.g. slow-consumer overflow).
func (s *MuxStream) Err() error {
	if s == nil || s.entry == nil {
		return nil
	}
	return s.entry.getErr()
}

// Close cancels this multiplexed stream locally and notifies the server without blocking readLoop.
func (s *MuxStream) Close() {
	if s == nil || s.cancel == nil {
		return
	}
	s.once.Do(s.cancel)
}

// MuxConn multiplexes concurrent IPC v4 RPC calls and streams over a single persistent connection.
type MuxConn struct {
	conn                net.Conn
	writeMu             sync.Mutex
	mu                  sync.Mutex
	pending             map[string]chan Frame
	streams             map[string]*muxStreamEntry
	seq                 atomic.Uint64
	frameVersion        atomic.Int64
	backpressureTimeout time.Duration
	stopCh              chan struct{}
	closed              bool
	done                chan struct{}
	once                sync.Once
	errMu               sync.Mutex
	err                 error
}

// DialMux opens a persistent multiplexed IPC v4 connection to dev0d.
func (c *Client) DialMux(ctx context.Context) (*MuxConn, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return nil, err
	}
	m := &MuxConn{
		conn:                conn,
		pending:             make(map[string]chan Frame),
		streams:             make(map[string]*muxStreamEntry),
		backpressureTimeout: defaultStreamBackpressureTimeout,
		stopCh:              make(chan struct{}),
		done:                make(chan struct{}),
	}
	m.frameVersion.Store(ProtocolVersion)
	go m.readLoop()
	return m, nil
}

// FrameVersion returns the wire protocol version used for outbound frames on m.
func (m *MuxConn) FrameVersion() int {
	v := int(m.frameVersion.Load())
	if !ValidateIPCv9Version(v) {
		return ProtocolVersion
	}
	return v
}

// SetFrameVersion overrides the outbound wire protocol version if v is supported.
func (m *MuxConn) SetFrameVersion(v int) error {
	if !ValidateIPCv9Version(v) {
		return fmt.Errorf("%w: unsupported protocol version %d (supported: %d..%d); upgrade via dev0 v9.x", ErrInvalidFrame, v, MinProtocolVersion, ProtocolVersion)
	}
	m.frameVersion.Store(int64(v))
	return nil
}

func (m *MuxConn) closeStreamLocked(streamID string, err error) *muxStreamEntry {
	entry, ok := m.streams[streamID]
	if !ok {
		return nil
	}
	delete(m.streams, streamID)
	if entry.closed {
		return nil
	}
	entry.closed = true
	entry.setErr(err)
	close(entry.done)
	close(entry.ch)
	return entry
}

func (m *MuxConn) writeFrame(f Frame) error {
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	_ = m.conn.SetWriteDeadline(time.Now().Add(defaultWriteTimeout))
	err := EncodeFrame(m.conn, f)
	_ = m.conn.SetWriteDeadline(time.Time{})
	return err
}

func (m *MuxConn) sendStreamClose(streamID string) {
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed {
		return
	}
	reqID := fmt.Sprintf("mux-%d", m.seq.Add(1))
	req, err := NewRequest(reqID, "stream.close", map[string]string{"streamId": streamID})
	if err != nil {
		return
	}
	req.Version = m.FrameVersion()
	_ = m.writeFrame(req)
}

func (m *MuxConn) deliverStreamFrame(f Frame) {
	m.mu.Lock()
	entry := m.streams[f.StreamID]
	if entry == nil || entry.closed {
		m.mu.Unlock()
		return
	}
	select {
	case entry.ch <- f:
		if f.EOF {
			m.closeStreamLocked(f.StreamID, nil)
		}
		m.mu.Unlock()
		return
	default:
		m.mu.Unlock()
	}

	timeout := m.backpressureTimeout
	if timeout <= 0 {
		timeout = defaultStreamBackpressureTimeout
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case <-entry.done:
			return
		case <-deadline.C:
			m.mu.Lock()
			evicted := m.closeStreamLocked(f.StreamID, errSlowStream)
			m.mu.Unlock()
			if evicted != nil {
				m.sendStreamClose(f.StreamID)
			}
			return
		case <-ticker.C:
			m.mu.Lock()
			cur := m.streams[f.StreamID]
			if cur != entry || entry.closed {
				m.mu.Unlock()
				return
			}
			select {
			case entry.ch <- f:
				if f.EOF {
					m.closeStreamLocked(f.StreamID, nil)
				}
				m.mu.Unlock()
				return
			default:
				m.mu.Unlock()
			}
		}
	}
}

func (m *MuxConn) readLoop() {
	defer close(m.done)
	defer func() {
		m.errMu.Lock()
		rErr := m.err
		m.errMu.Unlock()
		m.mu.Lock()
		m.closed = true
		for id, ch := range m.pending {
			close(ch)
			delete(m.pending, id)
		}
		for sid := range m.streams {
			m.closeStreamLocked(sid, rErr)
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
		if ValidateIPCv9Version(f.Version) && int64(f.Version) < m.frameVersion.Load() {
			m.frameVersion.Store(int64(f.Version))
		}
		switch f.Type {
		case FrameTypeResponse:
			m.mu.Lock()
			ch := m.pending[f.ID]
			delete(m.pending, f.ID)
			if ch != nil {
				select {
				case ch <- f:
				default:
				}
				close(ch)
			}
			m.mu.Unlock()
		case FrameTypeStream:
			m.deliverStreamFrame(f)
		}
	}
}

// Close shuts down the multiplexed IPC v4 connection and unblocks any stalled stream delivery.
func (m *MuxConn) Close() error {
	var err error
	m.once.Do(func() {
		m.mu.Lock()
		m.closed = true
		close(m.stopCh)
		m.mu.Unlock()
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
	req.Version = m.FrameVersion()
	ch := make(chan Frame, 1)
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return net.ErrClosed
	}
	m.pending[reqID] = ch
	m.mu.Unlock()

	if wErr := m.writeFrame(req); wErr != nil {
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

// OpenStream opens a multiplexed IPC v9 stream over m using DefaultStreamInitialCredits.
func (m *MuxConn) OpenStream(ctx context.Context, method string, params any) (*MuxStream, error) {
	return m.OpenStreamWithCredits(ctx, method, params, DefaultStreamInitialCredits)
}

// OpenStreamWithCredits opens a multiplexed IPC v9 stream with mandatory credit-based flow control.
func (m *MuxConn) OpenStreamWithCredits(ctx context.Context, method string, params any, initialCredits int) (*MuxStream, error) {
	if initialCredits < 0 {
		return nil, fmt.Errorf("%w: initialCredits must be >= 0", ErrInvalidFrame)
	}
	if initialCredits == 0 {
		initialCredits = DefaultStreamInitialCredits
	}
	streamID := fmt.Sprintf("st-%d", m.seq.Add(1))
	entry := &muxStreamEntry{
		ch:   make(chan Frame, defaultSubscriberBuffer),
		done: make(chan struct{}),
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, net.ErrClosed
	}
	m.streams[streamID] = entry
	m.mu.Unlock()

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			m.mu.Lock()
			m.closeStreamLocked(streamID, err)
			m.mu.Unlock()
			return nil, err
		}
		rawParams = b
	}
	openReq := map[string]any{
		"streamId": streamID,
		"method":   method,
		"params":   rawParams,
	}
	if initialCredits > 0 {
		openReq["initialCredits"] = initialCredits
	}
	var ack struct {
		StreamID string `json:"streamId"`
	}
	if err := m.Call(ctx, "stream.open", openReq, &ack); err != nil {
		m.mu.Lock()
		m.closeStreamLocked(streamID, err)
		m.mu.Unlock()
		return nil, err
	}
	return &MuxStream{
		ID:     streamID,
		entry:  entry,
		chunks: entry.ch,
		cancel: func() {
			m.mu.Lock()
			removed := m.closeStreamLocked(streamID, nil)
			m.mu.Unlock()
			if removed != nil {
				m.sendStreamClose(streamID)
			}
		},
		credits: func(cCtx context.Context, n int) (int, error) {
			return m.GrantStreamCredits(cCtx, streamID, n)
		},
	}, nil
}

// OpenCreditStream dials a multiplexed IPC v8 connection and opens a stream with
// credit-based flow control. Defaults to DefaultStreamInitialCredits when initialCredits <= 0.
// Callers must close both the returned MuxStream and MuxConn.
func (c *Client) OpenCreditStream(ctx context.Context, method string, params any, initialCredits int) (*MuxConn, *MuxStream, error) {
	if initialCredits <= 0 {
		initialCredits = DefaultStreamInitialCredits
	}
	muxConn, err := c.DialMux(ctx)
	if err != nil {
		return nil, nil, err
	}
	st, err := muxConn.OpenStreamWithCredits(ctx, method, params, initialCredits)
	if err != nil {
		_ = muxConn.Close()
		return nil, nil, err
	}
	return muxConn, st, nil
}

// GrantStreamCredits sends an IPC v8 `stream.credit` replenishment RPC for streamID.
func (m *MuxConn) GrantStreamCredits(ctx context.Context, streamID string, credits int) (int, error) {
	var ack struct {
		Available int `json:"available"`
	}
	if err := m.Call(ctx, "stream.credit", map[string]any{
		"streamId": streamID,
		"credits":  credits,
	}, &ack); err != nil {
		return 0, err
	}
	return ack.Available, nil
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
