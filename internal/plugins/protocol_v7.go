package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// ProtocolVersionV7 is the v9.0.0 Plugin Protocol v7 with stream cancellation,
	// host flow-control credits, and default-signed registries.
	ProtocolVersionV7 = 7

	// Protocol v7 flow-control and cancellation notification methods.
	MethodDBQueryStreamCancel = "db.query.stream.cancel"
	// #nosec G101 -- JSON-RPC method identifier, not a credential.
	MethodDBQueryStreamCredit = "db.query.stream.credit"

	maxDBStreamDuration     = 2 * time.Minute
	maxDBStreamChunksV7     = 20000
	maxDBStreamMaxRowsV7    = 500000
	defaultDBStreamCredits  = 16
	dbStreamEventBufCap     = defaultDBStreamCredits * 2
	dbStreamCreditBatchSize = 4
	dbStreamClosePollEvery  = 25 * time.Millisecond
)

// ErrPluginProtocolV4Retired is returned when a plugin only speaks retired Protocol v4 (or lower).
var ErrPluginProtocolV4Retired = errors.New("plugin protocol v4 was retired in v9.0.0; minimum supported protocolVersion is 8")

// ErrPluginProtocolV3Retired is returned when a plugin only speaks retired Protocol v3 (or lower).
var ErrPluginProtocolV3Retired = errors.New("plugin protocol v3 was retired; minimum supported protocolVersion is 8")

// DBQueryStreamCancelParams requests immediate cancellation of an active DB query stream.
type DBQueryStreamCancelParams struct {
	StreamID string `json:"streamId"`
	Reason   string `json:"reason,omitempty"`
}

// DBQueryStreamCreditParams grants additional chunk credits to a streaming plugin.
type DBQueryStreamCreditParams struct {
	StreamID string `json:"streamId"`
	Credits  int    `json:"credits"`
}

// DBQueryStreamEnd terminates an incremental `db.query.stream` notification stream.
type DBQueryStreamEnd struct {
	StreamID  string `json:"streamId"`
	TotalRows int    `json:"totalRows,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

type dbStreamEvent struct {
	isEnd bool
	chunk DBQueryStreamChunk
	end   DBQueryStreamEnd
}

type activeDBStream struct {
	id         string
	events     chan dbStreamEvent
	cancelOnce sync.Once
	cancelCh   chan struct{}
}

func newActiveDBStream(id string) *activeDBStream {
	return &activeDBStream{
		id:       id,
		events:   make(chan dbStreamEvent, dbStreamEventBufCap),
		cancelCh: make(chan struct{}),
	}
}

func (st *activeDBStream) cancel() {
	st.cancelOnce.Do(func() {
		close(st.cancelCh)
	})
}

func (mp *managedPlugin) registerStream(id string) *activeDBStream {
	st := newActiveDBStream(id)
	mp.streamMu.Lock()
	if mp.streams == nil {
		mp.streams = make(map[string]*activeDBStream)
	}
	mp.streams[id] = st
	mp.streamMu.Unlock()
	return st
}

func (mp *managedPlugin) lookupStream(id string) (*activeDBStream, bool) {
	mp.streamMu.Lock()
	defer mp.streamMu.Unlock()
	if mp.streams == nil {
		return nil, false
	}
	st, ok := mp.streams[id]
	return st, ok
}

func (mp *managedPlugin) unregisterStream(id string, st *activeDBStream) {
	st.cancel()
	mp.streamMu.Lock()
	if mp.streams != nil && mp.streams[id] == st {
		delete(mp.streams, id)
	}
	mp.streamMu.Unlock()
}

// NegotiateProtocolV7 delegates to NegotiateProtocolV9 (supports v9/v8/v7, rejects <= v6).
func (s *Supervisor) NegotiateProtocolV7(ctx context.Context, id string) (int, []string, error) {
	return s.NegotiateProtocolV9(ctx, id)
}

func (s *Supervisor) handleDBStreamNotification(mp *managedPlugin, method string, params json.RawMessage) {
	if !slices.Contains(mp.plugin.Manifest.Capabilities, CapDBDriverStream) {
		if s.cfg.OnLog != nil {
			s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected %s notification: db:driver:stream capability not granted", method))
		}
		return
	}
	switch method {
	case MethodDBQueryStreamChunk:
		var chunk DBQueryStreamChunk
		if err := json.Unmarshal(params, &chunk); err != nil {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected invalid %s frame: %v", method, err))
			}
			return
		}
		if strings.TrimSpace(chunk.StreamID) == "" {
			return
		}
		st, ok := mp.lookupStream(chunk.StreamID)
		if !ok {
			return
		}
		if len(chunk.Rows) > maxDBStreamBatchSize {
			s.deliverStreamEventNonBlocking(mp, st, dbStreamEvent{
				isEnd: true,
				end: DBQueryStreamEnd{
					StreamID: chunk.StreamID,
					Error:    fmt.Sprintf("db.query.stream.chunk exceeded batch size cap (%d)", maxDBStreamBatchSize),
				},
			})
			return
		}
		s.deliverStreamEventNonBlocking(mp, st, dbStreamEvent{chunk: chunk})
	case MethodDBQueryStreamEnd:
		var end DBQueryStreamEnd
		if err := json.Unmarshal(params, &end); err != nil {
			if s.cfg.OnLog != nil {
				s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("rejected invalid %s frame: %v", method, err))
			}
			return
		}
		if strings.TrimSpace(end.StreamID) == "" {
			return
		}
		st, ok := mp.lookupStream(end.StreamID)
		if !ok {
			return
		}
		s.deliverStreamEventNonBlocking(mp, st, dbStreamEvent{isEnd: true, end: end})
	}
}

// deliverStreamEventNonBlocking enqueues ev without ever blocking RPCClient.readLoop indefinitely.
// If a misbehaving plugin overflows the credit-bounded buffer, the stream is cancelled immediately
// instead of deadlocking readLoop.
func (s *Supervisor) deliverStreamEventNonBlocking(mp *managedPlugin, st *activeDBStream, ev dbStreamEvent) {
	select {
	case st.events <- ev:
		return
	case <-st.cancelCh:
		return
	default:
	}
	// Buffer full: cancel asynchronously so RPCClient.readLoop never deadlocks on stdio write backpressure.
	client := mp.client
	streamID := st.id
	go func() {
		_ = client.Notify(MethodDBQueryStreamCancel, DBQueryStreamCancelParams{
			StreamID: streamID,
			Reason:   "flow-control buffer exceeded",
		})
	}()
	st.cancel()
	if s.cfg.OnLog != nil {
		s.cfg.OnLog(mp.plugin.Manifest.ID, "warn", fmt.Sprintf("cancelled stream %s: flow-control buffer exceeded", st.id))
	}
}

// CancelDBQueryStream sends a `db.query.stream.cancel` notification for an active stream.
func (s *Supervisor) CancelDBQueryStream(id, streamID, reason string) error {
	mp, ok := s.get(id)
	if !ok {
		return fmt.Errorf("plugin %q is not running", id)
	}
	if st, found := mp.lookupStream(streamID); found {
		st.cancel()
	}
	return mp.client.Notify(MethodDBQueryStreamCancel, DBQueryStreamCancelParams{
		StreamID: strings.TrimSpace(streamID),
		Reason:   strings.TrimSpace(reason),
	})
}

func isLegacyStreamChunksPayload(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var legacy struct {
		Chunks []json.RawMessage `json:"chunks"`
	}
	return json.Unmarshal(raw, &legacy) == nil && len(legacy.Chunks) > 0
}

func rpcClientClosedState(c *RPCClient) (bool, error) {
	if c == nil {
		return true, ErrClientClosed
	}
	c.mu.Lock()
	closed := c.closed
	closeErr := c.closeErr
	c.mu.Unlock()
	if closed && closeErr == nil {
		closeErr = ErrClientClosed
	}
	return closed, closeErr
}

// StreamDBQueryViaPluginV7 invokes `db.query.stream` using incremental notification frames,
// host flow-control credits (`db.query.stream.credit`), and cancellation (`db.query.stream.cancel`)
// on early exit, context cancellation, or backpressure overflow.
// Initial credits are sent only after the stream is opened (`db.query.stream` response accepted
// or first chunk received for streamID). Plugin exit or EOF before `db.query.stream.end` returns
// immediately after draining any buffered events.
func (s *Supervisor) StreamDBQueryViaPluginV7(
	ctx context.Context,
	id string,
	req DBQueryStreamRequest,
	onChunk func(DBQueryStreamChunk) error,
) (int, error) {
	if strings.TrimSpace(req.SQL) == "" {
		return 0, errors.New("db.query.stream requires non-empty sql")
	}
	if len(req.SQL) > maxFormatterInputBytes {
		return 0, fmt.Errorf("sql input exceeds %d byte limit", maxFormatterInputBytes)
	}
	if req.BatchSize <= 0 || req.BatchSize > maxDBStreamBatchSize {
		req.BatchSize = 250
	}
	if req.MaxRows <= 0 || req.MaxRows > maxDBStreamMaxRowsV7 {
		req.MaxRows = 5000
	}
	mp, err := s.requirePluginCap(id, CapDBDriverStream)
	if err != nil {
		return 0, err
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, maxDBStreamDuration)
		defer cancel()
	}

	streamID := strings.TrimSpace(req.StreamID)
	if streamID == "" {
		streamID = fmt.Sprintf("s-%d-%d", time.Now().UnixNano(), mp.streamSeq.Add(1))
	}
	req.StreamID = streamID

	st := mp.registerStream(streamID)
	defer mp.unregisterStream(streamID, st)

	type rpcCallOutcome struct {
		raw json.RawMessage
		err error
	}
	rpcDone := make(chan rpcCallOutcome, 1)
	go func() {
		raw, callErr := mp.client.CallRaw(ctx, MethodDBQueryStream, req)
		rpcDone <- rpcCallOutcome{raw: raw, err: callErr}
	}()

	totalRows := 0
	chunkCount := 0
	pendingCredits := 0
	gotAnyChunk := false
	var creditOnce sync.Once
	sendInitialCredits := func() {
		creditOnce.Do(func() {
			_ = mp.client.Notify(MethodDBQueryStreamCredit, DBQueryStreamCreditParams{
				StreamID: streamID,
				Credits:  defaultDBStreamCredits,
			})
		})
	}
	sendCancel := func(reason string) {
		_ = mp.client.Notify(MethodDBQueryStreamCancel, DBQueryStreamCancelParams{
			StreamID: streamID,
			Reason:   reason,
		})
	}
	handleEvent := func(ev dbStreamEvent) (done bool, retErr error) {
		if ev.isEnd {
			if msg := strings.TrimSpace(ev.end.Error); msg != "" {
				return true, errors.New(s.cfg.Redact(msg))
			}
			return true, nil
		}
		gotAnyChunk = true
		sendInitialCredits()
		chunkCount++
		if chunkCount > maxDBStreamChunksV7 {
			sendCancel("max chunks exceeded")
			return true, fmt.Errorf("db.query.stream exceeded %d chunks cap", maxDBStreamChunksV7)
		}
		totalRows += len(ev.chunk.Rows)
		if totalRows > req.MaxRows {
			sendCancel("maxRows exceeded")
			return true, fmt.Errorf("db.query.stream exceeded maxRows cap (%d)", req.MaxRows)
		}
		if onChunk != nil {
			if err := onChunk(ev.chunk); err != nil {
				sendCancel("consumer aborted")
				return true, err
			}
		}
		pendingCredits++
		if pendingCredits >= dbStreamCreditBatchSize {
			_ = mp.client.Notify(MethodDBQueryStreamCredit, DBQueryStreamCreditParams{
				StreamID: streamID,
				Credits:  pendingCredits,
			})
			pendingCredits = 0
		}
		return false, nil
	}
	drainBuffered := func() (done bool, retErr error) {
		for {
			select {
			case ev := <-st.events:
				if d, e := handleEvent(ev); d {
					return true, e
				}
			default:
				return false, nil
			}
		}
	}

	var pluginDone <-chan struct{}
	if mp.done != nil {
		pluginDone = mp.done
	}
	closePoll := time.NewTicker(dbStreamClosePollEvery)
	defer closePoll.Stop()

	for {
		select {
		case <-ctx.Done():
			sendCancel("context cancelled")
			return totalRows, fmt.Errorf("db.query.stream timed out or cancelled: %w", ctx.Err())
		case <-st.cancelCh:
			if d, e := drainBuffered(); d {
				return totalRows, e
			}
			if closed, closeErr := rpcClientClosedState(mp.client); closed {
				return totalRows, fmt.Errorf("db.query.stream ended unexpectedly before stream end: %w", closeErr)
			}
			select {
			case <-pluginDone:
				return totalRows, errors.New("db.query.stream ended unexpectedly: plugin exited before stream end")
			default:
			}
			return totalRows, errors.New("db.query.stream cancelled due to flow-control overflow")
		case <-pluginDone:
			if d, e := drainBuffered(); d {
				return totalRows, e
			}
			return totalRows, errors.New("db.query.stream ended unexpectedly: plugin exited before stream end")
		case <-closePoll.C:
			if closed, closeErr := rpcClientClosedState(mp.client); closed {
				if d, e := drainBuffered(); d {
					return totalRows, e
				}
				return totalRows, fmt.Errorf("db.query.stream ended unexpectedly before stream end: %w", closeErr)
			}
		case ev := <-st.events:
			if d, e := handleEvent(ev); d {
				return totalRows, e
			}
		case out := <-rpcDone:
			if out.err != nil {
				sendCancel("rpc call failed")
				return totalRows, out.err
			}
			if !gotAnyChunk && isLegacyStreamChunksPayload(out.raw) {
				sendCancel("legacy payload rejected")
				return 0, errors.New("plugin returned legacy single-shot db.query.stream chunks payload; Plugin Protocol v8+ requires incremental db.query.stream.chunk/end notifications")
			}
			sendInitialCredits()
			rpcDone = nil
		}
	}
}
