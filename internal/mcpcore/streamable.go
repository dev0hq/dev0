package mcpcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const (
	// DefaultReplayRingSize caps the number of SSE events retained for Last-Event-ID replay.
	DefaultReplayRingSize = 128

	maxResourceSubSessions   = 128
	maxResourceSubsPerClient = 64
	maxResourceURILen        = 512
)

// WantsSSEResponse evaluates an HTTP Accept header using RFC 9110 q= quality weights
// to decide whether a Streamable HTTP response should use text/event-stream instead of JSON.
func WantsSSEResponse(accept string) bool {
	if strings.TrimSpace(accept) == "" {
		return false
	}
	var (
		sseQ      = -1.0
		jsonQ     = -1.0
		ssePos    = -1
		jsonPos   = -1
		sseSpec   = -1
		jsonSpec  = -1
		entryIdx  = 0
		hasAnySSE = false
	)
	for _, rawPart := range strings.Split(accept, ",") {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		segments := strings.Split(part, ";")
		mediaType := strings.ToLower(strings.TrimSpace(segments[0]))
		q := 1.0
		for _, param := range segments[1:] {
			k, v, ok := strings.Cut(param, "=")
			if !ok {
				continue
			}
			if !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || parsed < 0 || parsed > 1 {
				q = 0
			} else {
				q = parsed
			}
			break
		}
		switch mediaType {
		case "text/event-stream":
			hasAnySSE = true
			if sseSpec < 2 || (sseSpec == 2 && q > sseQ) {
				sseSpec = 2
				sseQ = q
				ssePos = entryIdx
			}
		case "application/json":
			if jsonSpec < 2 || (jsonSpec == 2 && q > jsonQ) {
				jsonSpec = 2
				jsonQ = q
				jsonPos = entryIdx
			}
		case "text/*":
			if sseSpec < 1 {
				sseSpec = 1
				sseQ = q
				ssePos = entryIdx
			}
		case "*/*":
			if jsonSpec < 0 {
				jsonSpec = 0
				jsonQ = q
				jsonPos = entryIdx
			}
			if sseSpec < 0 {
				sseSpec = 0
				sseQ = q
				ssePos = entryIdx
			}
		}
		entryIdx++
	}
	if !hasAnySSE {
		return false
	}
	if sseQ <= 0 {
		return false
	}
	if jsonQ <= 0 {
		return true
	}
	if sseQ > jsonQ {
		return true
	}
	if jsonQ > sseQ {
		return false
	}
	// Equal non-zero q-values: prefer the one appearing earlier unless SSE was matched only via wildcard.
	if sseSpec > jsonSpec {
		return true
	}
	if jsonSpec > sseSpec {
		return false
	}
	return ssePos < jsonPos
}

// SSEEvent represents a single numbered Server-Sent Event frame.
type SSEEvent struct {
	Seq   uint64
	ID    string
	Event string
	Data  []byte
}

// FormatSSEMessage serializes an SSEEvent as a Streamable HTTP SSE message frame.
// Always includes `event: message` (or ev.Event) and `id:` when ev.ID is set.
func FormatSSEMessage(ev SSEEvent) []byte {
	eventName := strings.TrimSpace(ev.Event)
	if eventName == "" {
		eventName = "message"
	}
	var buf bytes.Buffer
	buf.WriteString("event: ")
	buf.WriteString(eventName)
	buf.WriteByte('\n')
	if ev.ID != "" {
		buf.WriteString("id: ")
		buf.WriteString(ev.ID)
		buf.WriteByte('\n')
	}
	buf.WriteString("data: ")
	buf.Write(ev.Data)
	buf.WriteString("\n\n")
	return buf.Bytes()
}

// SSEReplayRing is a thread-safe bounded ring buffer of SSE events supporting Last-Event-ID replay.
type SSEReplayRing struct {
	mu       sync.Mutex
	capacity int
	seq      uint64
	events   []SSEEvent
}

// NewSSEReplayRing constructs a bounded replay ring with capacity (defaults to DefaultReplayRingSize).
func NewSSEReplayRing(capacity int) *SSEReplayRing {
	if capacity <= 0 {
		capacity = DefaultReplayRingSize
	}
	return &SSEReplayRing{
		capacity: capacity,
		events:   make([]SSEEvent, 0, capacity),
	}
}

// Append stores a copy of data under the next monotonic event ID and returns the recorded SSEEvent.
func (r *SSEReplayRing) Append(event string, data []byte) SSEEvent {
	if r == nil {
		return SSEEvent{Event: event, Data: append([]byte(nil), data...)}
	}
	name := strings.TrimSpace(event)
	if name == "" {
		name = "message"
	}
	cp := append([]byte(nil), data...)
	r.mu.Lock()
	r.seq++
	ev := SSEEvent{
		Seq:   r.seq,
		ID:    strconv.FormatUint(r.seq, 10),
		Event: name,
		Data:  cp,
	}
	if len(r.events) >= r.capacity {
		copy(r.events, r.events[1:])
		r.events[len(r.events)-1] = ev
	} else {
		r.events = append(r.events, ev)
	}
	r.mu.Unlock()
	return ev
}

// Since returns buffered events with sequence strictly greater than lastEventID.
// Invalid or empty IDs return nil (no replay).
func (r *SSEReplayRing) Since(lastEventID string) []SSEEvent {
	if r == nil {
		return nil
	}
	clean := strings.TrimSpace(lastEventID)
	if clean == "" {
		return nil
	}
	lastSeq, err := strconv.ParseUint(clean, 10, 64)
	if err != nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []SSEEvent
	for _, ev := range r.events {
		if ev.Seq > lastSeq {
			out = append(out, SSEEvent{
				Seq:   ev.Seq,
				ID:    ev.ID,
				Event: ev.Event,
				Data:  append([]byte(nil), ev.Data...),
			})
		}
	}
	return out
}

// Clear drops all buffered replay events (preserving monotonic sequence numbers).
func (r *SSEReplayRing) Clear() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.events = r.events[:0]
	r.mu.Unlock()
}

// ExtractNotificationURI extracts params.uri from a JSON-RPC notifications/resources/updated payload.
func ExtractNotificationURI(data []byte) string {
	var payload struct {
		Params struct {
			URI string `json:"uri"`
		} `json:"params"`
	}
	if len(data) == 0 || json.Unmarshal(data, &payload) != nil {
		return ""
	}
	return strings.TrimSpace(payload.Params.URI)
}

func validateResourceURI(uri string) (string, error) {
	clean := strings.TrimSpace(uri)
	if clean == "" {
		return "", errors.New("resource uri is required")
	}
	if len(clean) > maxResourceURILen {
		return "", fmt.Errorf("resource uri exceeds %d bytes", maxResourceURILen)
	}
	for _, r := range clean {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("resource uri contains control characters")
		}
	}
	return clean, nil
}

// ResourceSubTracker tracks explicit MCP resources/subscribe registrations per session.
// Sessions that have never called subscribe/unsubscribe remain unfiltered (legacy broadcast
// compatibility). Once a session subscribes or unsubscribes, notifications/resources/updated
// events are delivered to that session only for its explicitly subscribed URIs.
type ResourceSubTracker struct {
	mu       sync.Mutex
	sessions map[string]map[string]struct{}
}

// NewResourceSubTracker constructs a thread-safe resource subscription tracker.
func NewResourceSubTracker() *ResourceSubTracker {
	return &ResourceSubTracker{
		sessions: make(map[string]map[string]struct{}),
	}
}

// Subscribe registers uri for sessionID (empty sessionID represents the global/stateless bucket).
func (t *ResourceSubTracker) Subscribe(sessionID, uri string) error {
	if t == nil {
		return nil
	}
	cleanURI, err := validateResourceURI(uri)
	if err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sessions == nil {
		t.sessions = make(map[string]map[string]struct{})
	}
	set, exists := t.sessions[sid]
	if !exists {
		if len(t.sessions) >= maxResourceSubSessions {
			return errors.New("too many resource subscription sessions")
		}
		set = make(map[string]struct{})
		t.sessions[sid] = set
	}
	if _, already := set[cleanURI]; !already && len(set) >= maxResourceSubsPerClient {
		return errors.New("too many resource subscriptions for session")
	}
	set[cleanURI] = struct{}{}
	return nil
}

// Unsubscribe removes uri from sessionID's explicit subscription set.
// Keeps the session marked as explicitly managed so unsubscribing the last URI stops broadcasts.
func (t *ResourceSubTracker) Unsubscribe(sessionID, uri string) error {
	if t == nil {
		return nil
	}
	cleanURI, err := validateResourceURI(uri)
	if err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.sessions == nil {
		t.sessions = make(map[string]map[string]struct{})
	}
	set, exists := t.sessions[sid]
	if !exists {
		set = make(map[string]struct{})
		t.sessions[sid] = set
	}
	delete(set, cleanURI)
	return nil
}

// DeleteSession clears all explicit resource subscriptions for sessionID.
func (t *ResourceSubTracker) DeleteSession(sessionID string) {
	if t == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	t.mu.Lock()
	delete(t.sessions, sid)
	t.mu.Unlock()
}

// Clear drops all tracked subscriptions.
func (t *ResourceSubTracker) Clear() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.sessions = make(map[string]map[string]struct{})
	t.mu.Unlock()
}

// ShouldDeliver reports whether a resources/updated event for uri should be delivered to sessionID.
func (t *ResourceSubTracker) ShouldDeliver(sessionID, uri string) bool {
	if t == nil {
		return true
	}
	sid := strings.TrimSpace(sessionID)
	cleanURI := strings.TrimSpace(uri)
	t.mu.Lock()
	defer t.mu.Unlock()
	set, explicit := t.sessions[sid]
	if !explicit {
		return true
	}
	if cleanURI == "" {
		return false
	}
	_, ok := set[cleanURI]
	return ok
}

// ListSubscribed returns a snapshot of explicitly subscribed URIs for sessionID.
func (t *ResourceSubTracker) ListSubscribed(sessionID string) []string {
	if t == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	t.mu.Lock()
	defer t.mu.Unlock()
	set := t.sessions[sid]
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	return out
}
