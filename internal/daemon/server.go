package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultMaxClients       = 64
	defaultSubscriberBuffer = 64
	defaultWriteTimeout     = 2 * time.Second
)

// HandlerFunc executes a registered daemon RPC method and returns a JSON-serializable result.
type HandlerFunc func(ctx context.Context, params json.RawMessage) (any, error)

// StreamHandlerFunc executes a multiplexed IPC v4 stream, calling send(payload, eof) zero or more times.
type StreamHandlerFunc func(ctx context.Context, params json.RawMessage, send func(payload any, eof bool) error) error

// HelloParams describes client capabilities and expected daemon version for IPC v4 handshake.
type HelloParams struct {
	ClientVersion         string   `json:"clientVersion,omitempty"`
	ClientProtocol        int      `json:"clientProtocol,omitempty"`
	ExpectedVersion       string   `json:"expectedVersion,omitempty"`
	RequestedCapabilities []string `json:"requestedCapabilities,omitempty"`
}

// HelloResult reports negotiated IPC v4/v5 capabilities and upgrade handoff readiness.
type HelloResult struct {
	Version               string   `json:"version"`
	ProtocolVersion       int      `json:"protocolVersion"`
	MinProtocolVersion    int      `json:"minProtocolVersion,omitempty"`
	ServerProtocolVersion int      `json:"serverProtocolVersion,omitempty"`
	Capabilities          []string `json:"capabilities"`
	MatchedCapabilities   []string `json:"matchedCapabilities,omitempty"`
	PID                   int      `json:"pid"`
	StartedAt             string   `json:"startedAt"`
	UpgradeRequired       bool     `json:"upgradeRequired,omitempty"`
	HandoffReady          bool     `json:"handoffReady,omitempty"`
}

// StatusInfo describes the live state of a running dev0d daemon.
type StatusInfo struct {
	Version         string   `json:"version"`
	ProtocolVersion int      `json:"protocolVersion"`
	Capabilities    []string `json:"capabilities,omitempty"`
	PID             int      `json:"pid"`
	Endpoint        string   `json:"endpoint"`
	StartedAt       string   `json:"startedAt"`
	UptimeSeconds   int64    `json:"uptimeSeconds"`
	Clients         int      `json:"clients"`
	Subscribers     int      `json:"subscribers"`
	DroppedEvents   uint64   `json:"droppedEvents"`
	MemoryAllocMB   float64  `json:"memoryAllocMb"`
	MemorySysMB     float64  `json:"memorySysMb"`
	Goroutines      int      `json:"goroutines"`
	Custom          any      `json:"custom,omitempty"`
}

// ServerConfig configures a headless dev0d RPC server.
type ServerConfig struct {
	Version          string
	Endpoint         string
	MaxClients       int
	SubscriberBuffer int
	WriteTimeout     time.Duration
	Capabilities     []string
	StatusProvider   func() any
}

type clientConn struct {
	conn         net.Conn
	writeMu      sync.Mutex
	writeTimeout time.Duration
	cancel       context.CancelFunc
	streamsMu    sync.Mutex
	streams      map[string]context.CancelFunc
}

func (c *clientConn) closeAllStreams() {
	c.streamsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(c.streams))
	for id, cancel := range c.streams {
		cancels = append(cancels, cancel)
		delete(c.streams, id)
	}
	c.streamsMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (c *clientConn) send(f Frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.writeTimeout > 0 {
		_ = c.conn.SetWriteDeadline(time.Now().Add(c.writeTimeout))
	}
	return EncodeFrame(c.conn, f)
}

type subscriber struct {
	client  *clientConn
	version int
	topics  map[string]bool // empty means all topics
	ch      chan Frame
	done    chan struct{}
}

func withFrameVersion(f Frame, version int) Frame {
	if ValidateIPCv7Version(version) {
		f.Version = version
	}
	return f
}

func (s *subscriber) matches(event string) bool {
	if len(s.topics) == 0 {
		return true
	}
	if s.topics[event] {
		return true
	}
	for prefix := range s.topics {
		if strings.HasSuffix(prefix, "*") && strings.HasPrefix(event, strings.TrimSuffix(prefix, "*")) {
			return true
		}
	}
	return false
}

// Server implements the headless per-user dev0d IPC Protocol v4 RPC, multiplexed streaming, and event fan-out server.
type Server struct {
	cfg            ServerConfig
	startedAt      time.Time
	mu             sync.RWMutex
	handlers       map[string]HandlerFunc
	streamHandlers map[string]StreamHandlerFunc
	clients        map[*clientConn]struct{}
	subs           map[*subscriber]struct{}
	eventSeq       atomic.Uint64
	streamSeq      atomic.Uint64
	droppedEvents  atomic.Uint64
	activeClients  atomic.Int64
	activeSubs     atomic.Int64
	shuttingDown   atomic.Bool
	wg             sync.WaitGroup
}

// NewServer constructs a Server with built-in ping, version, hello, status, subscribe, and multiplexed stream handlers.
func NewServer(cfg ServerConfig) *Server {
	if cfg.MaxClients <= 0 {
		cfg.MaxClients = defaultMaxClients
	}
	if cfg.SubscriberBuffer <= 0 {
		cfg.SubscriberBuffer = defaultSubscriberBuffer
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = defaultWriteTimeout
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = "8.0.0-dev"
	}
	return &Server{
		cfg:            cfg,
		startedAt:      time.Now().UTC(),
		handlers:       make(map[string]HandlerFunc),
		streamHandlers: make(map[string]StreamHandlerFunc),
		clients:        make(map[*clientConn]struct{}),
		subs:           make(map[*subscriber]struct{}),
	}
}

// Register adds a custom RPC method handler without overriding reserved protocol methods.
func (s *Server) Register(method string, fn HandlerFunc) error {
	if fn == nil {
		return errors.New("handler cannot be nil")
	}
	if !validMethodRe.MatchString(method) {
		return fmt.Errorf("invalid rpc method %q", method)
	}
	switch method {
	case "ping", "version", "hello", "status", "subscribe", "stream.open", "stream.close":
		return fmt.Errorf("cannot override reserved method %q", method)
	}
	s.mu.Lock()
	s.handlers[method] = fn
	s.mu.Unlock()
	return nil
}

// RegisterStream adds a multiplexed IPC v4 streaming method handler.
func (s *Server) RegisterStream(method string, fn StreamHandlerFunc) error {
	if fn == nil {
		return errors.New("stream handler cannot be nil")
	}
	if !validMethodRe.MatchString(method) {
		return fmt.Errorf("invalid stream method %q", method)
	}
	s.mu.Lock()
	s.streamHandlers[method] = fn
	s.mu.Unlock()
	return nil
}

// Capabilities returns the sorted list of IPC v4 capabilities advertised by this server.
func (s *Server) Capabilities() []string {
	set := map[string]struct{}{
		"events":          {},
		"streams":         {},
		"upgrade-handoff": {},
	}
	for _, c := range s.cfg.Capabilities {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			set[trimmed] = struct{}{}
		}
	}
	s.mu.RLock()
	if _, ok := s.handlers["services.list"]; ok {
		set["services"] = struct{}{}
	}
	if _, ok := s.handlers["logs.recent"]; ok {
		set["logs"] = struct{}{}
	}
	if _, ok := s.handlers["logs.query_v2"]; ok {
		set["logs.v2"] = struct{}{}
	}
	if _, ok := s.handlers["pty.create"]; ok {
		set["pty"] = struct{}{}
	}
	if _, ok := s.handlers["db.pool.list"]; ok {
		set["db.pool"] = struct{}{}
	}
	if _, ok := s.handlers["window.broadcast"]; ok {
		set["window.sync"] = struct{}{}
	}
	if _, ok := s.handlers["proxy.status"]; ok {
		set["proxy.owner"] = struct{}{}
	}
	if _, ok := s.handlers["tunnel.list"]; ok {
		set["tunnel.owner"] = struct{}{}
	}
	if _, ok := s.handlers["jobs.list"]; ok {
		set["jobs.owner"] = struct{}{}
	}
	if _, ok := s.handlers["window.state.get"]; ok {
		set["window.state.v2"] = struct{}{}
	}
	if _, ok := s.handlers["window.lock.heartbeat"]; ok {
		set["window.sync.v3"] = struct{}{}
	}
	if _, ok := s.handlers["db.pool.pin"]; ok {
		set["db.pool.v2"] = struct{}{}
	}
	if _, ok := s.handlers["mcp.status"]; ok {
		set["mcp.hub.v3"] = struct{}{}
	}
	s.mu.RUnlock()
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// SnapshotStatus builds the current StatusInfo snapshot for this server.
func (s *Server) SnapshotStatus() StatusInfo {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	info := StatusInfo{
		Version:         s.cfg.Version,
		ProtocolVersion: ProtocolVersion,
		Capabilities:    s.Capabilities(),
		PID:             os.Getpid(),
		Endpoint:        s.cfg.Endpoint,
		StartedAt:       s.startedAt.Format(time.RFC3339),
		UptimeSeconds:   int64(time.Since(s.startedAt).Seconds()),
		Clients:         int(s.activeClients.Load()),
		Subscribers:     int(s.activeSubs.Load()),
		DroppedEvents:   s.droppedEvents.Load(),
		MemoryAllocMB:   float64(ms.Alloc) / (1024 * 1024),
		MemorySysMB:     float64(ms.Sys) / (1024 * 1024),
		Goroutines:      runtime.NumGoroutine(),
	}
	if s.cfg.StatusProvider != nil {
		info.Custom = s.cfg.StatusProvider()
	}
	return info
}

// Publish fans out an event frame to all matching subscribers without blocking on slow clients.
// If a subscriber's bounded queue is full, the event is dropped for that subscriber.
func (s *Server) Publish(event string, payload any) error {
	_, err := s.publishInternal(event, payload, false)
	return err
}

// PublishStrict fans out an event frame to all matching subscribers and returns an explicit
// error if frame construction fails or any matching subscriber queue drops the event.
func (s *Server) PublishStrict(event string, payload any) (int, error) {
	return s.publishInternal(event, payload, true)
}

func (s *Server) publishInternal(event string, payload any, strict bool) (int, error) {
	seq := s.eventSeq.Add(1)
	f, err := NewEvent(event, seq, payload)
	if err != nil {
		return 0, err
	}
	delivered := 0
	dropped := 0
	s.mu.RLock()
	for sub := range s.subs {
		if !sub.matches(event) {
			continue
		}
		select {
		case sub.ch <- f:
			delivered++
		default:
			dropped++
			s.droppedEvents.Add(1)
		}
	}
	s.mu.RUnlock()
	if strict && dropped > 0 {
		return delivered, fmt.Errorf("%s: event %q dropped for %d subscriber(s) (buffer full)", ErrCodeSlowClient, event, dropped)
	}
	return delivered, nil
}

// Serve accepts IPC connections on ln until ctx is cancelled, then gracefully closes
// all active clients and waits for connection goroutines to exit.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if ln == nil {
		return errors.New("listener cannot be nil")
	}
	if s.cfg.Endpoint == "" && ln.Addr() != nil {
		s.cfg.Endpoint = ln.Addr().String()
	}
	stopDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			s.shuttingDown.Store(true)
			_ = ln.Close()
			s.closeAllClients()
		case <-stopDone:
		}
	}()
	defer func() {
		s.shuttingDown.Store(true)
		close(stopDone)
		_ = ln.Close()
		s.closeAllClients()
		s.wg.Wait()
	}()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if s.shuttingDown.Load() || ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if int(s.activeClients.Load()) >= s.cfg.MaxClients {
			_ = conn.Close()
			continue
		}
		cCtx, cCancel := context.WithCancel(ctx)
		cc := &clientConn{
			conn:         conn,
			writeTimeout: s.cfg.WriteTimeout,
			cancel:       cCancel,
			streams:      make(map[string]context.CancelFunc),
		}
		s.mu.Lock()
		s.clients[cc] = struct{}{}
		s.mu.Unlock()
		s.activeClients.Add(1)

		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(cCtx, cc)
		}()
	}
}

func (s *Server) closeAllClients() {
	s.mu.Lock()
	list := make([]*clientConn, 0, len(s.clients))
	for cc := range s.clients {
		list = append(list, cc)
	}
	s.mu.Unlock()
	for _, cc := range list {
		cc.cancel()
		_ = cc.conn.Close()
	}
}

func (s *Server) handleConn(ctx context.Context, cc *clientConn) {
	var sub *subscriber
	defer func() {
		if sub != nil {
			s.removeSubscriber(sub)
		}
		cc.closeAllStreams()
		cc.cancel()
		_ = cc.conn.Close()
		s.mu.Lock()
		delete(s.clients, cc)
		s.mu.Unlock()
		s.activeClients.Add(-1)
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		frame, err := DecodeFrame(cc.conn)
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return
			}
			code := ErrCodeInvalidFrame
			if errors.Is(err, ErrFrameTooLarge) {
				code = ErrCodeFrameTooLarge
			}
			_ = cc.send(NewErrorResponse("error", code, err.Error()))
			return
		}
		if frame.Type != FrameTypeRequest {
			_ = cc.send(withFrameVersion(NewErrorResponse("error", ErrCodeInvalidFrame, "client must send request frames"), frame.Version))
			return
		}
		if s.shuttingDown.Load() {
			_ = cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeShutdown, "daemon is shutting down"), frame.Version))
			return
		}
		if frame.Method == "subscribe" {
			var params struct {
				Topics []string `json:"topics"`
			}
			if len(frame.Params) > 0 {
				if err := json.Unmarshal(frame.Params, &params); err != nil {
					_ = cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInvalidParams, err.Error()), frame.Version))
					continue
				}
			}
			if sub != nil {
				s.removeSubscriber(sub)
			}
			sub = s.addSubscriber(cc, frame.Version, params.Topics)
			resp, rErr := NewResponse(frame.ID, map[string]any{
				"subscribed": true,
				"topics":     params.Topics,
			})
			if rErr != nil {
				_ = cc.send(withFrameVersion(NewErrorResponse(frame.ID, ErrCodeInternal, rErr.Error()), frame.Version))
				continue
			}
			if err := cc.send(withFrameVersion(resp, frame.Version)); err != nil {
				return
			}
			continue
		}
		if frame.Method == "stream.open" {
			if err := s.handleStreamOpen(ctx, cc, frame); err != nil {
				return
			}
			continue
		}
		if frame.Method == "stream.close" {
			if err := s.handleStreamClose(cc, frame); err != nil {
				return
			}
			continue
		}

		resp := withFrameVersion(s.dispatch(ctx, frame), frame.Version)
		if err := cc.send(resp); err != nil {
			return
		}
	}
}

func (s *Server) handleStreamOpen(ctx context.Context, cc *clientConn, frame Frame) error {
	var params struct {
		StreamID string          `json:"streamId,omitempty"`
		Method   string          `json:"method"`
		Params   json.RawMessage `json:"params,omitempty"`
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
	sCtx, sCancel := context.WithCancel(ctx)
	cc.streamsMu.Lock()
	if prev, exists := cc.streams[streamID]; exists {
		prev()
	}
	cc.streams[streamID] = sCancel
	cc.streamsMu.Unlock()

	cleanupStream := func() {
		sCancel()
		cc.streamsMu.Lock()
		delete(cc.streams, streamID)
		cc.streamsMu.Unlock()
	}

	resp, rErr := NewResponse(frame.ID, map[string]any{
		"streamId": streamID,
		"method":   method,
	})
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
		var seq atomic.Uint64
		var eofSent atomic.Bool
		send := func(payload any, eof bool) error {
			if eof {
				eofSent.Store(true)
			}
			chunk, err := NewStreamChunk(streamID, seq.Add(1), payload, eof)
			if err != nil {
				return err
			}
			return cc.send(withFrameVersion(chunk, frameVer))
		}
		err := handler(sCtx, params.Params, send)
		if !eofSent.Load() && sCtx.Err() == nil {
			var payload any
			if err != nil {
				payload = map[string]string{"error": err.Error()}
			}
			if chunk, cErr := NewStreamChunk(streamID, seq.Add(1), payload, true); cErr == nil {
				_ = cc.send(withFrameVersion(chunk, frameVer))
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
	if ok {
		delete(cc.streams, params.StreamID)
	}
	cc.streamsMu.Unlock()
	if cancel != nil {
		cancel()
	}
	resp, _ := NewResponse(frame.ID, map[string]any{"closed": ok, "streamId": params.StreamID})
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
