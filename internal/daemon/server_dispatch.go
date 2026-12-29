package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func (s *Server) handleStreamOpen(ctx context.Context, cc *clientConn, frame Frame) error {
	var params struct {
		StreamID       string          `json:"streamId,omitempty"`
		Method         string          `json:"method"`
		Params         json.RawMessage `json:"params,omitempty"`
		InitialCredits int             `json:"initialCredits,omitempty"`
	}
	frameVer := frame.Version
	if len(frame.Params) == 0 || json.Unmarshal(frame.Params, &params) != nil {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, "invalid stream.open params"), frameVer))
	}
	method := strings.TrimSpace(params.Method)
	s.mu.RLock()
	handler, ok := s.streamHandlers[method]
	s.mu.RUnlock()
	if !ok {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeMethodNotFound, fmt.Sprintf("unknown stream method %q", method)), frameVer))
	}
	streamID := strings.TrimSpace(params.StreamID)
	if streamID == "" {
		streamID = fmt.Sprintf("st-%d", s.streamSeq.Add(1))
	}
	if err := validateID(streamID); err != nil {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, err.Error()), frameVer))
	}
	if params.InitialCredits < 0 {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, "initialCredits must be >= 0"), frameVer))
	}
	// IPC v9 enforces mandatory per-stream credit flow control on all multiplexed streams.
	// When omitted (0), default to DefaultStreamInitialCredits.
	fc := NewStreamFlowController(params.InitialCredits)
	sCtx, sCancel := context.WithCancel(ctx)
	cc.streamsMu.Lock()
	if prev, exists := cc.streams[streamID]; exists {
		prev()
	}
	if prevFC, exists := cc.streamCredits[streamID]; exists {
		prevFC.Close()
	}
	cc.streams[streamID] = sCancel
	if cc.streamCredits == nil {
		cc.streamCredits = make(map[string]*StreamFlowController)
	}
	cc.streamCredits[streamID] = fc
	cc.streamsMu.Unlock()

	cleanupStream := func() {
		fc.Close()
		sCancel()
		cc.streamsMu.Lock()
		if cc.streamCredits[streamID] == fc {
			delete(cc.streams, streamID)
			delete(cc.streamCredits, streamID)
		}
		cc.streamsMu.Unlock()
	}

	ackPayload := map[string]any{
		"streamId": streamID,
		"method":   method,
		"credits":  fc.Available(),
	}
	resp, rErr := NewResponse(frame.ID, ackPayload)
	if rErr != nil {
		cleanupStream()
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInternal, rErr.Error()), frameVer))
	}
	if err := cc.send(withFrameVersion(resp, frameVer)); err != nil {
		cleanupStream()
		return err
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cleanupStream()
		var (
			seq     atomic.Uint64
			eofSent atomic.Bool
			sendMu  sync.Mutex
		)
		send := func(payload any, eof bool) error {
			if !eof {
				if err := fc.Acquire(sCtx); err != nil {
					return err
				}
			}
			sendMu.Lock()
			defer sendMu.Unlock()
			if eof {
				if eofSent.Swap(true) {
					return nil
				}
			} else if eofSent.Load() {
				return ErrStreamClosed
			}
			chunk, err := NewStreamChunk(streamID, seq.Add(1), payload, eof)
			if err != nil {
				return err
			}
			return cc.send(withFrameVersion(chunk, frameVer))
		}
		err := handler(sCtx, params.Params, send)
		// Guarantee EOF on normal return, handler error, OR explicit stream.close
		// (unless the parent connection/server context itself is closing).
		if ctx.Err() == nil && !s.shuttingDown.Load() {
			sendMu.Lock()
			alreadySent := eofSent.Swap(true)
			sendMu.Unlock()
			if !alreadySent {
				var payload any
				if err != nil && sCtx.Err() == nil {
					payload = map[string]string{"error": err.Error()}
				}
				if chunk, cErr := NewStreamChunk(streamID, seq.Add(1), payload, true); cErr == nil {
					_ = cc.send(withFrameVersion(chunk, frameVer))
				}
			}
		}
	}()
	return nil
}

func (s *Server) handleStreamClose(cc *clientConn, frame Frame) error {
	var params struct {
		StreamID string `json:"streamId"`
	}
	if len(frame.Params) == 0 || json.Unmarshal(frame.Params, &params) != nil || strings.TrimSpace(params.StreamID) == "" {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, "streamId is required"), frame.Version))
	}
	cc.streamsMu.Lock()
	cancel, ok := cc.streams[params.StreamID]
	fc := cc.streamCredits[params.StreamID]
	if ok {
		delete(cc.streams, params.StreamID)
	}
	delete(cc.streamCredits, params.StreamID)
	cc.streamsMu.Unlock()
	if fc != nil {
		fc.Close()
	}
	if cancel != nil {
		cancel()
	}
	resp, _ := NewResponse(frame.ID, map[string]any{"closed": ok, "streamId": params.StreamID})
	return cc.send(withFrameVersion(resp, frame.Version))
}

func (s *Server) handleStreamCredit(cc *clientConn, frame Frame) error {
	var params struct {
		StreamID string `json:"streamId"`
		Credits  int    `json:"credits"`
	}
	if len(frame.Params) == 0 || json.Unmarshal(frame.Params, &params) != nil || strings.TrimSpace(params.StreamID) == "" {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, "streamId and positive credits are required"), frame.Version))
	}
	cc.streamsMu.Lock()
	fc := cc.streamCredits[params.StreamID]
	cc.streamsMu.Unlock()
	if fc == nil {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, fmt.Sprintf("credit flow control not active for stream %q", params.StreamID)), frame.Version))
	}
	avail, err := fc.Grant(params.Credits)
	if err != nil {
		return cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, err.Error()), frame.Version))
	}
	resp, _ := NewResponse(frame.ID, map[string]any{"streamId": params.StreamID, "available": avail})
	return cc.send(withFrameVersion(resp, frame.Version))
}

func (s *Server) handleHello(raw json.RawMessage) (HelloResult, error) {
	var p HelloParams
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &p); err != nil {
			return HelloResult{}, fmt.Errorf("invalid hello params: %w", err)
		}
	}
	negotiated, err := NegotiateProtocolVersion(p.ClientProtocol)
	if err != nil {
		return HelloResult{}, err
	}
	caps := s.Capabilities()
	var matched []string
	for _, req := range p.RequestedCapabilities {
		req = strings.TrimSpace(req)
		if req != "" && slices.Contains(caps, req) {
			matched = append(matched, req)
		}
	}
	expected := strings.TrimSpace(p.ExpectedVersion)
	if expected == "" {
		expected = strings.TrimSpace(p.ClientVersion)
	}
	upgradeReq := expected != "" && expected != s.cfg.Version
	return HelloResult{
		Version:               s.cfg.Version,
		ProtocolVersion:       negotiated,
		MinProtocolVersion:    MinProtocolVersion,
		ServerProtocolVersion: ProtocolVersion,
		Capabilities:          caps,
		MatchedCapabilities:   matched,
		PID:                   os.Getpid(),
		StartedAt:             s.startedAt.Format(time.RFC3339),
		UpgradeRequired:       upgradeReq,
		HandoffReady:          true,
	}, nil
}

func (s *Server) dispatch(ctx context.Context, frame Frame) Frame {
	var (
		res any
		err error
	)
	switch frame.Method {
	case "ping":
		res = map[string]any{
			"pong": true,
			"time": time.Now().UTC().Format(time.RFC3339Nano),
		}
	case "version":
		res = map[string]any{
			"version":         s.cfg.Version,
			"protocolVersion": ProtocolVersion,
			"capabilities":    s.Capabilities(),
			"pid":             os.Getpid(),
			"startedAt":       s.startedAt.Format(time.RFC3339),
		}
	case "hello":
		res, err = s.handleHello(frame.Params)
	case "status":
		res = s.SnapshotStatus()
	default:
		s.mu.RLock()
		h, ok := s.handlers[frame.Method]
		s.mu.RUnlock()
		if !ok {
			return NewErrorResponse(frame.ID, ErrCodeMethodNotFound, fmt.Sprintf("unknown method %q", frame.Method))
		}
		res, err = h(ctx, frame.Params)
	}
	if err != nil {
		return NewErrorResponse(frame.ID, ErrCodeInternal, err.Error())
	}
	resp, rErr := NewResponse(frame.ID, res)
	if rErr != nil {
		return NewErrorResponse(frame.ID, ErrCodeInternal, rErr.Error())
	}
	return resp
}

func (s *Server) addSubscriber(cc *clientConn, version int, topics []string) *subscriber {
	topicMap := make(map[string]bool, len(topics))
	for _, t := range topics {
		t = strings.TrimSpace(t)
		if t != "" {
			topicMap[t] = true
		}
	}
	sub := &subscriber{
		client:  cc,
		version: version,
		topics:  topicMap,
		ch:      make(chan Frame, s.cfg.SubscriberBuffer),
		done:    make(chan struct{}),
	}
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	s.activeSubs.Add(1)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-sub.done:
				return
			case f := <-sub.ch:
				if err := sub.client.send(withFrameVersion(f, sub.version)); err != nil {
					_ = sub.client.conn.Close()
					return
				}
			}
		}
	}()
	return sub
}

func (s *Server) removeSubscriber(sub *subscriber) {
	s.mu.Lock()
	if _, ok := s.subs[sub]; !ok {
		s.mu.Unlock()
		return
	}
	delete(s.subs, sub)
	s.mu.Unlock()
	close(sub.done)
	s.activeSubs.Add(-1)
}
