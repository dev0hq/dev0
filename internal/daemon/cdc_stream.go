package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// CDCEventTopic is the IPC event topic published when a daemon-owned CDC event arrives.
	CDCEventTopic = "db:cdc-event"
	// CDCStreamMethod is the multiplexed IPC stream method for credit-controlled CDC event delivery.
	// Uses dot notation to satisfy validMethodRe while envelopes carry topic "db:cdc-event".
	CDCStreamMethod = "db.cdc.event"
	// DefaultCDCRingSize bounds retained CDC events in daemon memory.
	DefaultCDCRingSize = 500
	// MaxCDCRingSize caps configurable CDC ring buffer capacity.
	MaxCDCRingSize = 5000
	// defaultCDCSubBuffer bounds each live stream subscriber's in-flight queue.
	defaultCDCSubBuffer = 128
)

// CDCStreamEvent is the daemon IPC wire representation of a normalized change-data-capture event.
type CDCStreamEvent struct {
	ID           string         `json:"id"`
	Seq          uint64         `json:"seq"`
	SessionID    string         `json:"sessionId,omitempty"`
	Engine       string         `json:"engine"`
	Table        string         `json:"table"`
	Op           string         `json:"op"`
	PK           string         `json:"pk,omitempty"`
	Row          map[string]any `json:"row,omitempty"`
	Before       map[string]any `json:"before,omitempty"`
	CapturedAtMs int64          `json:"capturedAtMs"`
	Source       string         `json:"source"`
	Mode         string         `json:"mode,omitempty"`
}

// CDCStreamChunk wraps a single CDC event emitted on the db.cdc.event credit-controlled stream.
type CDCStreamChunk struct {
	Topic string         `json:"topic"`
	Event CDCStreamEvent `json:"event"`
}

// CDCStreamOpenParams configures a client subscription to the db.cdc.event IPC stream.
type CDCStreamOpenParams struct {
	SessionID string `json:"sessionId,omitempty"`
	Table     string `json:"table,omitempty"`
	SinceSeq  uint64 `json:"sinceSeq,omitempty"`
	Replay    bool   `json:"replay,omitempty"`
}

// CDCHubStats reports ring buffer and fan-out health counters for CDCEventHub.
type CDCHubStats struct {
	Seq               uint64 `json:"seq"`
	Buffered          int    `json:"buffered"`
	Subscribers       int    `json:"subscribers"`
	DroppedEvents     uint64 `json:"droppedEvents"`
	Invalidations     uint64 `json:"invalidations"`
	InvalidationErrs  uint64 `json:"invalidationErrors"`
	LastInvalidateErr string `json:"lastInvalidateError,omitempty"`
}

// CDCRedisInvalidateFunc lets callers hook optional Redis cache invalidation without
// coupling internal/daemon to internal/redisx.
type CDCRedisInvalidateFunc func(ctx context.Context, ev CDCStreamEvent) error

type cdcSubscriber struct {
	sessionID string
	table     string
	ch        chan CDCStreamEvent
}

func (sub *cdcSubscriber) matches(ev CDCStreamEvent) bool {
	if sub.sessionID != "" && ev.SessionID != sub.sessionID {
		return false
	}
	if sub.table != "" && !strings.EqualFold(ev.Table, sub.table) {
		return false
	}
	return true
}

// CDCEventHub retains a bounded ring of CDC events, fans them out to credit-controlled
// IPC stream subscribers, and invokes an optional Redis invalidation callback.
type CDCEventHub struct {
	mu                sync.Mutex
	ringSize          int
	seq               uint64
	dropped           uint64
	events            []CDCStreamEvent
	subs              map[*cdcSubscriber]struct{}
	onInvalidate      CDCRedisInvalidateFunc
	invalidations     uint64
	invalidationErrs  uint64
	lastInvalidateErr string
}

// NewCDCEventHub constructs a bounded CDC event hub with an optional Redis invalidation hook.
func NewCDCEventHub(ringSize int, onInvalidate CDCRedisInvalidateFunc) *CDCEventHub {
	if ringSize <= 0 {
		ringSize = DefaultCDCRingSize
	}
	if ringSize > MaxCDCRingSize {
		ringSize = MaxCDCRingSize
	}
	return &CDCEventHub{
		ringSize:     ringSize,
		subs:         make(map[*cdcSubscriber]struct{}),
		onInvalidate: onInvalidate,
	}
}

// SetRedisInvalidator replaces the optional Redis cache invalidation callback.
func (h *CDCEventHub) SetRedisInvalidator(fn CDCRedisInvalidateFunc) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.onInvalidate = fn
	h.mu.Unlock()
}

// Publish records ev in the bounded ring, fans it out to matching live subscribers,
// and triggers the optional Redis invalidation callback (without blocking subscriber fan-out).
func (h *CDCEventHub) Publish(ctx context.Context, ev CDCStreamEvent) CDCStreamEvent {
	if h == nil {
		return ev
	}
	if ctx == nil {
		ctx = context.Background()
	}
	h.mu.Lock()
	h.seq++
	ev.Seq = h.seq
	if ev.ID == "" {
		ev.ID = fmt.Sprintf("cdc-ev-%d", ev.Seq)
	}
	if ev.CapturedAtMs <= 0 {
		ev.CapturedAtMs = time.Now().UnixMilli()
	}
	h.events = append(h.events, ev)
	if len(h.events) > h.ringSize {
		overflow := len(h.events) - h.ringSize
		if overflow > 0 {
			h.dropped += uint64(overflow)
		}
		copy(h.events, h.events[overflow:])
		h.events = h.events[:h.ringSize]
	}
	for sub := range h.subs {
		if !sub.matches(ev) {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			h.dropped++
		}
	}
	invalidateFn := h.onInvalidate
	h.mu.Unlock()

	if invalidateFn != nil && shouldInvalidateForOp(ev.Op) {
		err := invalidateFn(ctx, ev)
		h.mu.Lock()
		h.invalidations++
		if err != nil {
			h.invalidationErrs++
			h.lastInvalidateErr = err.Error()
		} else {
			h.lastInvalidateErr = ""
		}
		h.mu.Unlock()
	}
	return ev
}

func shouldInvalidateForOp(op string) bool {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "insert", "update", "delete", "truncate", "stream":
		return true
	default:
		return false
	}
}

// PublishAndFanout records ev on h and broadcasts it on srv under CDCEventTopic ("db:cdc-event").
func (h *CDCEventHub) PublishAndFanout(ctx context.Context, srv *Server, ev CDCStreamEvent) CDCStreamEvent {
	stored := h.Publish(ctx, ev)
	if srv != nil {
		_ = srv.Publish(CDCEventTopic, CDCStreamChunk{
			Topic: CDCEventTopic,
			Event: stored,
		})
	}
	return stored
}

// EventsSince returns buffered events matching sessionID/table with Seq > sinceSeq.
func (h *CDCEventHub) EventsSince(sessionID, table string, sinceSeq uint64, limit int) []CDCStreamEvent {
	if h == nil {
		return nil
	}
	if limit <= 0 || limit > h.ringSize {
		limit = h.ringSize
	}
	sessionID = strings.TrimSpace(sessionID)
	table = strings.TrimSpace(table)
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]CDCStreamEvent, 0)
	for _, ev := range h.events {
		if ev.Seq <= sinceSeq {
			continue
		}
		if sessionID != "" && ev.SessionID != sessionID {
			continue
		}
		if table != "" && !strings.EqualFold(ev.Table, table) {
			continue
		}
		out = append(out, ev)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// Subscribe attaches a live subscriber channel and returns an unsubscribe cleanup function.
// If replay is true, matching buffered events with Seq > sinceSeq are enqueued synchronously
// under the hub lock so no events are lost or duplicated across the replay/live boundary.
func (h *CDCEventHub) Subscribe(sessionID, table string, sinceSeq uint64, replay bool, bufSize int) (<-chan CDCStreamEvent, func()) {
	if bufSize <= 0 {
		bufSize = defaultCDCSubBuffer
	}
	sub := &cdcSubscriber{
		sessionID: strings.TrimSpace(sessionID),
		table:     strings.TrimSpace(table),
		ch:        make(chan CDCStreamEvent, bufSize),
	}
	h.mu.Lock()
	if replay {
		for _, ev := range h.events {
			if ev.Seq <= sinceSeq || !sub.matches(ev) {
				continue
			}
			select {
			case sub.ch <- ev:
			default:
				h.dropped++
			}
		}
	}
	h.subs[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs, sub)
			h.mu.Unlock()
		})
	}
	return sub.ch, cancel
}

// Stats returns a point-in-time snapshot of hub counters.
func (h *CDCEventHub) Stats() CDCHubStats {
	if h == nil {
		return CDCHubStats{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return CDCHubStats{
		Seq:               h.seq,
		Buffered:          len(h.events),
		Subscribers:       len(h.subs),
		DroppedEvents:     h.dropped,
		Invalidations:     h.invalidations,
		InvalidationErrs:  h.invalidationErrs,
		LastInvalidateErr: h.lastInvalidateErr,
	}
}

// RegisterCDCStreamHandler attaches the credit-controlled db.cdc.event stream handler to srv.
// All frames are flow-controlled by Server's mandatory StreamFlowController (IPC v9/v10).
func RegisterCDCStreamHandler(srv *Server, hub *CDCEventHub) error {
	if srv == nil {
		return errors.New("daemon server cannot be nil")
	}
	if hub == nil {
		return errors.New("cdc event hub cannot be nil")
	}
	return srv.RegisterStream(CDCStreamMethod, func(ctx context.Context, raw json.RawMessage, send func(payload any, eof bool) error) error {
		var p CDCStreamOpenParams
		if trimmed := strings.TrimSpace(string(raw)); trimmed != "" && trimmed != "null" {
			if err := json.Unmarshal(raw, &p); err != nil {
				return fmt.Errorf("invalid %s params: %w", CDCStreamMethod, err)
			}
		}
		replay := p.Replay || p.SinceSeq > 0
		ch, unsub := hub.Subscribe(p.SessionID, p.Table, p.SinceSeq, replay, defaultCDCSubBuffer)
		defer unsub()

		for {
			select {
			case <-ctx.Done():
				return nil
			case ev := <-ch:
				if err := send(CDCStreamChunk{
					Topic: CDCEventTopic,
					Event: ev,
				}, false); err != nil {
					if ctx.Err() != nil {
						return nil
					}
					return err
				}
			}
		}
	})
}
