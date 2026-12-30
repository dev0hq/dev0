package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

// CDCHandleResolver resolves a *sql.DB handle (and optional release func) for a daemon-owned CDC session.
// Callers may also supply a Postgres replication connection string when engine == "postgres".
type CDCHandleResolver func(ctx context.Context, connID, engine string) (handle *sql.DB, pgConnString string, release func(), err error)

// CDCWiringOptions configures RegisterCDCStreamHandlers without importing internal/redisx, internal/app, or Wails.
type CDCWiringOptions struct {
	Resolver          CDCHandleResolver
	RedisHook         db.CDCRedisHook
	OnRedisInvalidate daemon.CDCRedisInvalidateFunc
	CheckOwned        func() bool
	RingSize          int
}

// DaemonCDCRegistry owns daemon-managed CDC sessions and their event fan-out hub.
type DaemonCDCRegistry struct {
	mu         sync.Mutex
	srv        *daemon.Server
	hub        *daemon.CDCEventHub
	resolver   CDCHandleResolver
	hook       db.CDCRedisHook
	checkOwned func() bool
	sessions   map[string]*managedCDCSession
}

type managedCDCSession struct {
	id           string
	cfg          db.CDCHybridConfig
	hybrid       *db.CDCHybridFeed
	pollMu       sync.Mutex
	stopped      atomic.Bool
	eventCount   *atomic.Uint64
	lastPollAtMs atomic.Int64
	cancel       context.CancelFunc
	done         chan struct{}
	release      func()
}

func (r *DaemonCDCRegistry) requireOwned() error {
	if r.checkOwned != nil && !r.checkOwned() {
		return daemon.ErrDataPlaneNotOwned
	}
	return nil
}

func (r *DaemonCDCRegistry) sessionStatus(s *managedCDCSession) db.CDCHybridStatus {
	st := s.hybrid.Status()
	st.Running = !s.stopped.Load()
	st.ViaDaemon = true
	if s.eventCount != nil {
		if n := s.eventCount.Load(); n > st.EventCount {
			st.EventCount = n
		}
	}
	if ts := s.lastPollAtMs.Load(); ts > st.LastPollAtMs {
		st.LastPollAtMs = ts
	}
	switch st.Mode {
	case db.CDCModeTrigger:
		st.Source = "sqlite_trigger"
	case db.CDCModeLogical:
		st.Source = "pg_logical"
	}
	st.CDCStatus.Mode = string(st.Mode)
	st.CDCStatus.FallbackReason = st.FallbackReason
	return st
}

func buildDaemonPostgresConnString(conn store.DBConnection, password string) string {
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	port := conn.Port
	if port <= 0 {
		port = 5432
	}
	u := &url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/" + strings.TrimPrefix(strings.TrimSpace(conn.DatabaseName), "/"),
	}
	if conn.Username != "" || password != "" {
		u.User = url.UserPassword(conn.Username, password)
	}
	q := u.Query()
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	switch mode {
	case "disable", "require", "verify-ca", "verify-full":
		q.Set("sslmode", mode)
	case "skip-verify":
		q.Set("sslmode", "require")
	case "":
		if strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1" {
			q.Set("sslmode", "disable")
		} else {
			q.Set("sslmode", "verify-full")
		}
	}
	if conn.ReadOnly {
		q.Set("default_transaction_read_only", "on")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func decodeCDCParams[T any](raw json.RawMessage) (T, error) {
	var out T
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return out, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

func toDaemonCDCEvent(sessionID string, mode db.CDCMode, ev db.CDCEvent) daemon.CDCStreamEvent {
	return daemon.CDCStreamEvent{
		ID:           ev.ID,
		Seq:          ev.Seq,
		SessionID:    sessionID,
		Engine:       ev.Engine,
		Table:        ev.Table,
		Op:           ev.Op,
		PK:           ev.PK,
		Row:          ev.Row,
		Before:       ev.Before,
		CapturedAtMs: ev.CapturedAtMs,
		Source:       ev.Source,
		Mode:         string(mode),
	}
}

// RegisterCDCStreamHandlers registers the credit-controlled db.cdc.event stream
// (emitting topic "db:cdc-event") and db.cdc.{start,stop,poll,list,status,events} RPC methods
// onto srv. It returns the created DaemonCDCRegistry so the caller can close all active
// feeds during daemon shutdown.
func RegisterCDCStreamHandlers(srv *daemon.Server, opts CDCWiringOptions) (*DaemonCDCRegistry, error) {
	if srv == nil {
		return nil, fmt.Errorf("daemon server cannot be nil")
	}
	hub := daemon.NewCDCEventHub(opts.RingSize, opts.OnRedisInvalidate)
	if err := daemon.RegisterCDCStreamHandler(srv, hub); err != nil {
		return nil, err
	}
	reg := &DaemonCDCRegistry{
		srv:        srv,
		hub:        hub,
		resolver:   opts.Resolver,
		hook:       opts.RedisHook,
		checkOwned: opts.CheckOwned,
		sessions:   make(map[string]*managedCDCSession),
	}
	if err := srv.Register("db.cdc.start", reg.handleStart); err != nil {
		return nil, err
	}
	if err := srv.Register("db.cdc.stop", reg.handleStop); err != nil {
		return nil, err
	}
	if err := srv.Register("db.cdc.poll", reg.handlePoll); err != nil {
		return nil, err
	}
	if err := srv.Register("db.cdc.list", reg.handleList); err != nil {
		return nil, err
	}
	if err := srv.Register("db.cdc.status", reg.handleStatus); err != nil {
		return nil, err
	}
	if err := srv.Register("db.cdc.events", reg.handleEvents); err != nil {
		return nil, err
	}
	return reg, nil
}

// Hub returns the underlying daemon CDC event hub (useful for tests and optional Redis invalidation wiring).
func (r *DaemonCDCRegistry) Hub() *daemon.CDCEventHub {
	if r == nil {
		return nil
	}
	return r.hub
}

// Close stops every active CDC session and releases resolved database handles.
func (r *DaemonCDCRegistry) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	list := make([]*managedCDCSession, 0, len(r.sessions))
	for id, s := range r.sessions {
		list = append(list, s)
		delete(r.sessions, id)
	}
	r.mu.Unlock()
	for _, s := range list {
		s.stop()
	}
}

func (s *managedCDCSession) stop() {
	s.stopped.Store(true)
	if s.cancel != nil {
		s.cancel()
	}
	if s.done != nil {
		select {
		case <-s.done:
		case <-time.After(2 * time.Second):
		}
	}
	if s.release != nil {
		s.release()
		s.release = nil
	}
}

type cdcStartRequest struct {
	SessionID         string `json:"sessionId,omitempty"`
	ConnID            string `json:"connId,omitempty"`
	Engine            string `json:"engine"`
	Table             string `json:"table"`
	PKColumn          string `json:"pkColumn,omitempty"`
	CursorColumn      string `json:"cursorColumn,omitempty"`
	PollIntervalMs    int    `json:"pollIntervalMs,omitempty"`
	MaxBatch          int    `json:"maxBatch,omitempty"`
	RedactSecrets     *bool  `json:"redactSecrets,omitempty"`
	StreamKey         string `json:"streamKey,omitempty"`
	SlotName          string `json:"slotName,omitempty"`
	PublicationName   string `json:"publicationName,omitempty"`
	AllowPollFallback *bool  `json:"allowPollFallback,omitempty"`
}

func (r *DaemonCDCRegistry) handleStart(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := r.requireOwned(); err != nil {
		return nil, err
	}
	req, err := decodeCDCParams[cdcStartRequest](raw)
	if err != nil {
		return nil, err
	}
	eng := strings.ToLower(strings.TrimSpace(req.Engine))
	if eng == "" {
		return nil, fmt.Errorf("engine is required")
	}
	var (
		handle       *sql.DB
		pgConnString string
		release      func()
	)
	if eng != "redis" {
		if r.resolver == nil {
			return nil, fmt.Errorf("no CDC database handle resolver configured")
		}
		handle, pgConnString, release, err = r.resolver(ctx, strings.TrimSpace(req.ConnID), eng)
		if err != nil {
			return nil, fmt.Errorf("resolve CDC handle: %s", store.Redact(err.Error()))
		}
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		sessionID = fmt.Sprintf("cdc-%s-%d", eng, time.Now().UnixMilli())
	}
	cfg := db.CDCHybridConfig{
		CDCSourceSpec: db.CDCSourceSpec{
			SessionID:      sessionID,
			Engine:         eng,
			Table:          req.Table,
			PKColumn:       req.PKColumn,
			CursorColumn:   req.CursorColumn,
			PollIntervalMs: req.PollIntervalMs,
			MaxBatch:       req.MaxBatch,
			RedactSecrets:  req.RedactSecrets,
			StreamKey:      req.StreamKey,
		},
		SlotName:          req.SlotName,
		PublicationName:   req.PublicationName,
		AllowPollFallback: req.AllowPollFallback,
	}
	hybrid, err := db.NewCDCHybridFeed(cfg, handle, r.hook)
	if err != nil {
		if release != nil {
			release()
		}
		return nil, err
	}

	evCount := &atomic.Uint64{}
	sCtx, sCancel := context.WithCancel(context.Background())
	var logicalAttempt func(context.Context) error
	if eng == "postgres" && strings.TrimSpace(pgConnString) != "" && strings.TrimSpace(cfg.SlotName) != "" && strings.TrimSpace(cfg.PublicationName) != "" {
		redact := cfg.RedactSecrets == nil || *cfg.RedactSecrets
		logicalAttempt = func(lCtx context.Context) error {
			return db.StartPostgresLogicalReplication(
				lCtx,
				pgConnString,
				cfg.SlotName,
				cfg.PublicationName,
				0,
				redact,
				func(ev db.CDCEvent) error {
					r.hub.PublishAndFanout(lCtx, r.srv, toDaemonCDCEvent(sessionID, db.CDCModeLogical, ev))
					evCount.Add(1)
					return nil
				},
			)
		}
	}

	// Activate synchronously for SQLite triggers; for Postgres logical streams attempt setup in background
	// with automatic polling fallback on privilege error.
	var mode db.CDCMode
	if eng == "sqlite" {
		mode, err = hybrid.Activate(ctx, nil)
		if err != nil {
			sCancel()
			if release != nil {
				release()
			}
			return nil, err
		}
	} else {
		mode = db.CDCModePoll
		if logicalAttempt != nil {
			mode = db.CDCModeLogical
		}
	}

	done := make(chan struct{})
	sess := &managedCDCSession{
		id:         sessionID,
		cfg:        cfg,
		hybrid:     hybrid,
		eventCount: evCount,
		cancel:     sCancel,
		done:       done,
		release:    release,
	}
	r.mu.Lock()
	prev := r.sessions[sessionID]
	r.sessions[sessionID] = sess
	r.mu.Unlock()
	if prev != nil {
		prev.stop()
	}

	go func() {
		defer close(done)
		if logicalAttempt != nil {
			if _, actErr := hybrid.Activate(sCtx, logicalAttempt); actErr == nil || sCtx.Err() != nil {
				return
			}
			if cfg.AllowPollFallback != nil && !*cfg.AllowPollFallback {
				return
			}
		}
		intervalMs := cfg.PollIntervalMs
		if intervalMs < 100 {
			intervalMs = 1000
		}
		_, _ = r.emitPollOnce(sCtx, sess)
		ticker := time.NewTicker(time.Duration(intervalMs) * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-sCtx.Done():
				return
			case <-ticker.C:
				_, _ = r.emitPollOnce(sCtx, sess)
			}
		}
	}()

	st := r.sessionStatus(sess)
	st.Mode = mode
	st.CDCStatus.Mode = string(mode)
	switch mode {
	case db.CDCModeTrigger:
		st.Source = "sqlite_trigger"
	case db.CDCModeLogical:
		st.Source = "pg_logical"
	}
	return st, nil
}

func (r *DaemonCDCRegistry) emitPollOnce(ctx context.Context, sess *managedCDCSession) ([]daemon.CDCStreamEvent, error) {
	sess.pollMu.Lock()
	defer sess.pollMu.Unlock()
	if sess.stopped.Load() {
		return []daemon.CDCStreamEvent{}, nil
	}
	evs, err := sess.hybrid.PollOnce(ctx)
	sess.lastPollAtMs.Store(time.Now().UnixMilli())
	if err != nil {
		return []daemon.CDCStreamEvent{}, err
	}
	if len(evs) == 0 {
		return []daemon.CDCStreamEvent{}, nil
	}
	mode := sess.hybrid.Status().Mode
	stored := make([]daemon.CDCStreamEvent, 0, len(evs))
	for _, ev := range evs {
		se := r.hub.PublishAndFanout(ctx, r.srv, toDaemonCDCEvent(sess.id, mode, ev))
		if sess.eventCount != nil {
			sess.eventCount.Add(1)
		}
		stored = append(stored, se)
	}
	return stored, nil
}

func (r *DaemonCDCRegistry) handlePoll(ctx context.Context, raw json.RawMessage) (any, error) {
	if err := r.requireOwned(); err != nil {
		return nil, err
	}
	req, err := decodeCDCParams[struct {
		SessionID string `json:"sessionId"`
	}](raw)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.SessionID)
	r.mu.Lock()
	sess := r.sessions[id]
	r.mu.Unlock()
	if sess == nil {
		return nil, fmt.Errorf("unknown CDC session %q", id)
	}
	evs, err := r.emitPollOnce(ctx, sess)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"events": evs,
		"status": r.sessionStatus(sess),
	}, nil
}

func (r *DaemonCDCRegistry) handleStop(_ context.Context, raw json.RawMessage) (any, error) {
	req, err := decodeCDCParams[struct {
		SessionID string `json:"sessionId"`
	}](raw)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.SessionID)
	r.mu.Lock()
	sess := r.sessions[id]
	delete(r.sessions, id)
	r.mu.Unlock()
	if sess == nil {
		return map[string]any{"stopped": false, "sessionId": id}, nil
	}
	sess.stop()
	return map[string]any{"stopped": true, "sessionId": id}, nil
}

func (r *DaemonCDCRegistry) handleList(_ context.Context, _ json.RawMessage) (any, error) {
	if err := r.requireOwned(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	out := make([]db.CDCHybridStatus, 0, len(r.sessions))
	for _, s := range r.sessions {
		out = append(out, r.sessionStatus(s))
	}
	r.mu.Unlock()
	return out, nil
}

func (r *DaemonCDCRegistry) handleStatus(_ context.Context, raw json.RawMessage) (any, error) {
	if err := r.requireOwned(); err != nil {
		return nil, err
	}
	req, err := decodeCDCParams[struct {
		SessionID string `json:"sessionId,omitempty"`
	}](raw)
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(req.SessionID)
	if id == "" {
		return r.hub.Stats(), nil
	}
	r.mu.Lock()
	sess := r.sessions[id]
	r.mu.Unlock()
	if sess == nil {
		return nil, fmt.Errorf("unknown CDC session %q", id)
	}
	return r.sessionStatus(sess), nil
}

func (r *DaemonCDCRegistry) handleEvents(_ context.Context, raw json.RawMessage) (any, error) {
	if err := r.requireOwned(); err != nil {
		return nil, err
	}
	req, err := decodeCDCParams[struct {
		SessionID string `json:"sessionId,omitempty"`
		Table     string `json:"table,omitempty"`
		SinceSeq  uint64 `json:"sinceSeq,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}](raw)
	if err != nil {
		return nil, err
	}
	return r.hub.EventsSince(req.SessionID, req.Table, req.SinceSeq, req.Limit), nil
}
