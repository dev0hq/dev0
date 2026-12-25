package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxRegisteredWindows    = 64
	maxSyncPayloadBytes     = 64 << 10 // 64 KiB
	defaultWindowSyncBuffer = 32
)

var (
	validSyncWindowIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	validSyncTopicRe    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$`)
)

// WindowRecord tracks an open dev0 GUI window connected to the multi-window sync hub.
type WindowRecord struct {
	WindowID        string    `json:"windowId"`
	ModuleID        string    `json:"moduleId,omitempty"`
	TargetID        string    `json:"targetId,omitempty"`
	Title           string    `json:"title,omitempty"`
	ActiveWorkspace string    `json:"activeWorkspace,omitempty"`
	Focused         bool      `json:"focused,omitempty"`
	RegisteredAt    time.Time `json:"registeredAt,omitempty"`
	LastSeenAt      time.Time `json:"lastSeenAt,omitempty"`
}

// WindowSyncMessage is broadcast across registered dev0 windows via bounded fan-out.
type WindowSyncMessage struct {
	Topic        string          `json:"topic"`
	SourceWindow string          `json:"sourceWindow,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	SentAt       string          `json:"sentAt,omitempty"`
	Seq          uint64          `json:"seq,omitempty"`
}

// WindowSyncHub maintains open window registrations and performs bounded non-blocking broadcasts.
type WindowSyncHub struct {
	mu        sync.RWMutex
	windows   map[string]WindowRecord
	subs      map[string]map[chan WindowSyncMessage]struct{}
	seq       atomic.Uint64
	dropped   atomic.Uint64
	stateInit sync.Once
	state     *windowStateStore
}

// NewWindowSyncHub constructs a new WindowSyncHub.
func NewWindowSyncHub() *WindowSyncHub {
	return &WindowSyncHub{
		windows: make(map[string]WindowRecord),
		subs:    make(map[string]map[chan WindowSyncMessage]struct{}),
	}
}

// Register inserts or refreshes a window entry in the hub.
func (h *WindowSyncHub) Register(rec WindowRecord) error {
	id := strings.TrimSpace(rec.WindowID)
	if !validSyncWindowIDRe.MatchString(id) {
		return fmt.Errorf("invalid windowId %q", rec.WindowID)
	}
	if hasControlChars(rec.Title) || hasControlChars(rec.ActiveWorkspace) {
		return errors.New("window record contains control characters")
	}
	now := time.Now().UTC()
	rec.WindowID = id
	rec.ModuleID = strings.TrimSpace(rec.ModuleID)
	rec.TargetID = strings.TrimSpace(rec.TargetID)
	rec.Title = strings.TrimSpace(rec.Title)
	rec.ActiveWorkspace = strings.TrimSpace(rec.ActiveWorkspace)
	rec.LastSeenAt = now

	h.mu.Lock()
	defer h.mu.Unlock()
	if existing, ok := h.windows[id]; ok {
		rec.RegisteredAt = existing.RegisteredAt
	} else {
		if len(h.windows) >= maxRegisteredWindows {
			return fmt.Errorf("window registry full (max %d)", maxRegisteredWindows)
		}
		rec.RegisteredAt = now
	}
	h.windows[id] = rec
	return nil
}

// Unregister removes a window record from the hub.
func (h *WindowSyncHub) Unregister(windowID string) {
	id := strings.TrimSpace(windowID)
	h.mu.Lock()
	delete(h.windows, id)
	if set, ok := h.subs[id]; ok {
		for ch := range set {
			close(ch)
		}
		delete(h.subs, id)
	}
	h.mu.Unlock()
}

// List returns a sorted snapshot of registered windows.
func (h *WindowSyncHub) List() []WindowRecord {
	h.mu.RLock()
	out := make([]WindowRecord, 0, len(h.windows))
	for _, w := range h.windows {
		out = append(out, w)
	}
	h.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].WindowID < out[j].WindowID })
	return out
}

// Subscribe attaches a bounded channel receiving broadcast sync messages for windowID.
func (h *WindowSyncHub) Subscribe(windowID string) (<-chan WindowSyncMessage, func(), error) {
	id := strings.TrimSpace(windowID)
	if !validSyncWindowIDRe.MatchString(id) {
		return nil, nil, fmt.Errorf("invalid windowId %q", windowID)
	}
	ch := make(chan WindowSyncMessage, defaultWindowSyncBuffer)
	h.mu.Lock()
	if h.subs[id] == nil {
		h.subs[id] = make(map[chan WindowSyncMessage]struct{})
	}
	h.subs[id][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			h.mu.Lock()
			if set, ok := h.subs[id]; ok {
				if _, exists := set[ch]; exists {
					delete(set, ch)
					close(ch)
				}
				if len(set) == 0 {
					delete(h.subs, id)
				}
			}
			h.mu.Unlock()
		})
	}
	return ch, cancel, nil
}

// Broadcast validates msg and fans it out non-blockingly to all subscribed windows (except source).
func (h *WindowSyncHub) Broadcast(msg WindowSyncMessage) (WindowSyncMessage, int, error) {
	topic := strings.TrimSpace(msg.Topic)
	if !validSyncTopicRe.MatchString(topic) {
		return WindowSyncMessage{}, 0, fmt.Errorf("invalid sync topic %q", msg.Topic)
	}
	if len(msg.Payload) > maxSyncPayloadBytes {
		return WindowSyncMessage{}, 0, fmt.Errorf("window sync payload exceeds %d bytes", maxSyncPayloadBytes)
	}
	if len(msg.Payload) > 0 && !json.Valid(msg.Payload) {
		return WindowSyncMessage{}, 0, errors.New("window sync payload must be valid json")
	}
	msg.Topic = topic
	msg.SourceWindow = strings.TrimSpace(msg.SourceWindow)
	msg.Seq = h.seq.Add(1)
	msg.SentAt = time.Now().UTC().Format(time.RFC3339Nano)

	delivered := 0
	h.mu.RLock()
	for winID, set := range h.subs {
		if msg.SourceWindow != "" && winID == msg.SourceWindow {
			continue
		}
		for ch := range set {
			select {
			case ch <- msg:
				delivered++
			default:
				h.dropped.Add(1)
			}
		}
	}
	h.mu.RUnlock()
	return msg, delivered, nil
}

// DroppedCount returns the total number of sync messages dropped due to slow subscribers.
func (h *WindowSyncHub) DroppedCount() uint64 {
	return h.dropped.Load()
}
