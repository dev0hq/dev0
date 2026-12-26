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
	// ProtocolVersionV6 is the v8.0.0 Plugin Protocol v6 with incremental DB query streaming frames.
	ProtocolVersionV6 = 6
	// PluginProtocolVersion is the current active Plugin Protocol version in v8.0.0.
	PluginProtocolVersion = ProtocolVersionV6

	// Protocol v6 streaming notification methods (replacing single-shot {chunks:[...]} RPC responses).
	MethodDBQueryStreamChunk = "db.query.stream.chunk"
	MethodDBQueryStreamEnd   = "db.query.stream.end"

	maxDBStreamDuration  = 2 * time.Minute
	maxDBStreamChunksV6  = 20000
	maxDBStreamMaxRowsV6 = 500000
	dbStreamEventBufCap  = 16
)

// ErrPluginProtocolV3Retired is returned when a plugin only speaks retired Protocol v3 (or lower).
var ErrPluginProtocolV3Retired = errors.New("plugin protocol v3 was retired in v8.0.0; minimum supported protocolVersion is 4")

// DBQueryStreamEnd terminates an incremental v6 `db.query.stream` notification stream.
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

// NegotiateProtocolV6 negotiates Plugin Protocol v6 with a running plugin, falling back
// cleanly to v5 or v4 while rejecting retired v3 and v2 plugins with explicit errors.
func (s *Supervisor) NegotiateProtocolV6(ctx context.Context, id string) (int, []string, error) {
	mp, ok := s.get(id)
	if !ok {
		return 0, nil, fmt.Errorf("plugin %q is not running", id)
	}
	raw, err := mp.client.CallRaw(ctx, MethodPluginHello, HelloParams{
		ProtocolVersion:    PluginProtocolVersion,
		MinProtocolVersion: MinPluginProtocolVersion,
		Capabilities:       append([]string(nil), mp.plugin.Manifest.Capabilities...),
	})
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == rpcErrMethodNotFound {
			return 0, nil, ErrPluginProtocolV3Retired
		}
		return 0, nil, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr != nil {
		return 0, nil, fmt.Errorf("decode plugin.hello result: %w", uerr)
	}
	switch res.ProtocolVersion {
	case ProtocolVersionV6, ProtocolVersionV5, ProtocolVersionV4:
		mp.mu.Lock()
		mp.protocolVersion = res.ProtocolVersion
		mp.features = append([]string(nil), res.Features...)
		mp.mu.Unlock()
		return res.ProtocolVersion, res.Features, nil
	default:
		if res.ProtocolVersion == 3 {
			return 0, nil, ErrPluginProtocolV3Retired
		}
		if res.ProtocolVersion <= 2 {
			return 0, nil, ErrPluginProtocolV2Retired
		}
		return 0, nil, fmt.Errorf("unsupported plugin protocolVersion %d (supported: %d..%d)", res.ProtocolVersion, MinPluginProtocolVersion, PluginProtocolVersion)
	}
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
			s.deliverStreamEvent(st, dbStreamEvent{
				isEnd: true,
				end: DBQueryStreamEnd{
					StreamID: chunk.StreamID,
					Error:    fmt.Sprintf("db.query.stream.chunk exceeded batch size cap (%d)", maxDBStreamBatchSize),
				},
			})
			return
		}
		s.deliverStreamEvent(st, dbStreamEvent{chunk: chunk})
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
		s.deliverStreamEvent(st, dbStreamEvent{isEnd: true, end: end})
	}
}

func (s *Supervisor) deliverStreamEvent(st *activeDBStream, ev dbStreamEvent) {
	select {
	case st.events <- ev:
	case <-st.cancelCh:
	}
}

// StreamDBQueryViaPluginV6 invokes `db.query.stream` using incremental newline-delimited
// `db.query.stream.chunk` and `db.query.stream.end` notification frames (lifting the 1 MiB
// single-shot response limit while enforcing bounded per-frame, chunk, row, and timeout caps).
func (s *Supervisor) StreamDBQueryViaPluginV6(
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
	if req.MaxRows <= 0 || req.MaxRows > maxDBStreamMaxRowsV6 {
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
	rpcFinished := false
	gotAnyChunk := false

	for {
		select {
		case <-ctx.Done():
			return totalRows, fmt.Errorf("db.query.stream timed out or cancelled: %w", ctx.Err())
		case ev := <-st.events:
			if ev.isEnd {
				if msg := strings.TrimSpace(ev.end.Error); msg != "" {
					return totalRows, errors.New(s.cfg.Redact(msg))
				}
				return totalRows, nil
			}
			gotAnyChunk = true
			chunkCount++
			if chunkCount > maxDBStreamChunksV6 {
				return totalRows, fmt.Errorf("db.query.stream exceeded %d chunks cap", maxDBStreamChunksV6)
			}
			totalRows += len(ev.chunk.Rows)
			if totalRows > req.MaxRows {
				return totalRows, fmt.Errorf("db.query.stream exceeded maxRows cap (%d)", req.MaxRows)
			}
			if onChunk != nil {
				if err := onChunk(ev.chunk); err != nil {
					return totalRows, err
				}
			}
		case out := <-rpcDone:
			rpcFinished = true
			if out.err != nil {
				return totalRows, out.err
			}
			// Reject legacy single-shot {chunks:[...]} RPC responses in Plugin Protocol v6.
			if !gotAnyChunk && len(out.raw) > 0 {
				var legacy struct {
					Chunks []json.RawMessage `json:"chunks"`
				}
				if json.Unmarshal(out.raw, &legacy) == nil && len(legacy.Chunks) > 0 {
					return 0, errors.New("plugin returned legacy single-shot db.query.stream chunks payload; Plugin Protocol v6 requires incremental db.query.stream.chunk/end notifications")
				}
			}
			if rpcFinished {
				// Keep draining until db.query.stream.end arrives (or ctx deadline expires).
				rpcDone = nil
			}
		}
	}
}
