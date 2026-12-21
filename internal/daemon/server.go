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

// StatusInfo describes the live state of a running dev0d daemon.
type StatusInfo struct {
	Version         string  `json:"version"`
	ProtocolVersion int     `json:"protocolVersion"`
	PID             int     `json:"pid"`
	Endpoint        string  `json:"endpoint"`
	StartedAt       string  `json:"startedAt"`
	UptimeSeconds   int64   `json:"uptimeSeconds"`
	Clients         int     `json:"clients"`
	Subscribers     int     `json:"subscribers"`
	DroppedEvents   uint64  `json:"droppedEvents"`
	MemoryAllocMB   float64 `json:"memoryAllocMb"`
	MemorySysMB     float64 `json:"memorySysMb"`
	Goroutines      int     `json:"goroutines"`
	Custom          any     `json:"custom,omitempty"`
}

// ServerConfig configures a headless dev0d RPC server.
type ServerConfig struct {
	Version          string
	Endpoint         string
	MaxClients       int
	SubscriberBuffer int
	WriteTimeout     time.Duration
	StatusProvider   func() any
}

type clientConn struct {
	conn         net.Conn
	writeMu      sync.Mutex
	writeTimeout time.Duration
	cancel       context.CancelFunc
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
	client *clientConn
	topics map[string]bool // empty means all topics
	ch     chan Frame
	done   chan struct{}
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

// Server implements the headless per-user dev0d IPC Protocol v3 RPC and event fan-out server.
type Server struct {
	cfg           ServerConfig
	startedAt     time.Time
	mu            sync.RWMutex
	handlers      map[string]HandlerFunc
	clients       map[*clientConn]struct{}
	subs          map[*subscriber]struct{}
	eventSeq      atomic.Uint64
	droppedEvents atomic.Uint64
	activeClients atomic.Int64
	activeSubs    atomic.Int64
	shuttingDown  atomic.Bool
	wg            sync.WaitGroup
}

// NewServer constructs a Server with built-in ping, version, status, and subscribe handlers.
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
		cfg.Version = "3.0.0-dev"
	}
	return &Server{
		cfg:       cfg,
		startedAt: time.Now().UTC(),
		handlers:  make(map[string]HandlerFunc),
		clients:   make(map[*clientConn]struct{}),
		subs:      make(map[*subscriber]struct{}),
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
	case "ping", "version", "status", "subscribe":
		return fmt.Errorf("cannot override reserved method %q", method)
	}
	s.mu.Lock()
	s.handlers[method] = fn
	s.mu.Unlock()
	return nil
}

// SnapshotStatus builds the current StatusInfo snapshot for this server.
func (s *Server) SnapshotStatus() StatusInfo {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	info := StatusInfo{
		Version:         s.cfg.Version,
		ProtocolVersion: ProtocolVersion,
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
	seq := s.eventSeq.Add(1)
	f, err := NewEvent(event, seq, payload)
	if err != nil {
		return err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for sub := range s.subs {
		if !sub.matches(event) {
			continue
		}
		select {
		case sub.ch <- f:
		default:
			s.droppedEvents.Add(1)
		}
	}
	return nil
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
			_ = cc.send(NewErrorResponse("error", ErrCodeInvalidFrame, "client must send request frames"))
			return
		}
		if s.shuttingDown.Load() {
			_ = cc.send(NewErrorResponse(frame.ID, ErrCodeShutdown, "daemon is shutting down"))
			return
		}
		if frame.Method == "subscribe" {
			var params struct {
				Topics []string `json:"topics"`
			}
			if len(frame.Params) > 0 {
				if err := json.Unmarshal(frame.Params, &params); err != nil {
					_ = cc.send(NewErrorResponse(frame.ID, ErrCodeInvalidParams, err.Error()))
					continue
				}
			}
			if sub != nil {
				s.removeSubscriber(sub)
			}
			sub = s.addSubscriber(cc, params.Topics)
			resp, rErr := NewResponse(frame.ID, map[string]any{
				"subscribed": true,
				"topics":     params.Topics,
			})
			if rErr != nil {
				_ = cc.send(NewErrorResponse(frame.ID, ErrCodeInternal, rErr.Error()))
				continue
			}
			if err := cc.send(resp); err != nil {
				return
			}
			continue
		}

		resp := s.dispatch(ctx, frame)
		if err := cc.send(resp); err != nil {
			return
		}
	}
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
		}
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

func (s *Server) addSubscriber(cc *clientConn, topics []string) *subscriber {
	topicMap := make(map[string]bool, len(topics))
	for _, t := range topics {
		t = strings.TrimSpace(t)
		if t != "" {
			topicMap[t] = true
		}
	}
	sub := &subscriber{
		client: cc,
		topics: topicMap,
		ch:     make(chan Frame, s.cfg.SubscriberBuffer),
		done:   make(chan struct{}),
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
				if err := sub.client.send(f); err != nil {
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
