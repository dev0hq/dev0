package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/mcpcore"
)

const (
	// MCPProtocolVersionV5 is the MCP Streamable HTTP 2025-06-18 protocol revision.
	MCPProtocolVersionV5 = "2025-06-18"
	// MCPProtocolVersionV4 is the MCP Streamable HTTP 2025-03-26 protocol revision.
	MCPProtocolVersionV4 = "2025-03-26"
	// MCPProtocolVersionLegacy is the legacy 2024-11-05 MCP protocol revision retained for negotiation.
	MCPProtocolVersionLegacy = "2024-11-05"
	// MCPSessionHeader is the standard Streamable HTTP session identifier header.
	MCPSessionHeader = "Mcp-Session-Id"

	maxInProcessMCPSessions = 64
	defaultMCPSessionTTL    = 30 * time.Minute
)

type mcpNotifySub struct {
	sessionID string
	ch        chan mcpNotification
	closeOnce sync.Once
}

func (s *mcpNotifySub) send(note mcpNotification) bool {
	var sent bool
	defer func() { _ = recover() }()
	select {
	case s.ch <- note:
		sent = true
	default:
	}
	return sent
}

func (s *mcpNotifySub) close() {
	s.closeOnce.Do(func() { close(s.ch) })
}

type mcpHTTPSession struct {
	id         string
	protocol   string
	lastSeenAt time.Time
	subs       map[uint64]*mcpNotifySub
}

type mcpHTTPSessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[string]*mcpHTTPSession
	onDelete func(sessionID string)
}

func (s *mcpHTTPSessionStore) setOnDelete(fn func(sessionID string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onDelete = fn
	s.mu.Unlock()
}

func newMCPHTTPSessionStore(ttl time.Duration) *mcpHTTPSessionStore {
	if ttl <= 0 {
		ttl = defaultMCPSessionTTL
	}
	return &mcpHTTPSessionStore{
		ttl:      ttl,
		sessions: make(map[string]*mcpHTTPSession),
	}
}

func negotiateAppMCPProtocolVersion(rawParams json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 && json.Unmarshal(rawParams, &p) == nil {
		switch strings.TrimSpace(p.ProtocolVersion) {
		case MCPProtocolVersionLegacy:
			return MCPProtocolVersionLegacy
		case MCPProtocolVersionV4:
			return MCPProtocolVersionV4
		case MCPProtocolVersionV5:
			return MCPProtocolVersionV5
		}
	}
	return MCPProtocolVersionV5
}

func (s *mcpHTTPSessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.sessions {
		if now.Sub(sess.lastSeenAt) >= s.ttl {
			for sid, sub := range sess.subs {
				sub.close()
				delete(sess.subs, sid)
			}
			delete(s.sessions, id)
			if s.onDelete != nil {
				s.onDelete(id)
			}
		}
	}
}

func (s *mcpHTTPSessionStore) create(protocol string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if len(s.sessions) >= maxInProcessMCPSessions {
		var oldestID string
		var oldestAt time.Time
		for k, v := range s.sessions {
			if oldestID == "" || v.lastSeenAt.Before(oldestAt) {
				oldestID = k
				oldestAt = v.lastSeenAt
			}
		}
		if oldestID != "" {
			if old := s.sessions[oldestID]; old != nil {
				for sid, sub := range old.subs {
					sub.close()
					delete(old.subs, sid)
				}
			}
			delete(s.sessions, oldestID)
			if s.onDelete != nil {
				s.onDelete(oldestID)
			}
		}
	}
	s.sessions[id] = &mcpHTTPSession{
		id:         id,
		protocol:   protocol,
		lastSeenAt: now,
		subs:       make(map[uint64]*mcpNotifySub),
	}
	return id, nil
}

func (s *mcpHTTPSessionStore) touch(id string) bool {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	sess, ok := s.sessions[clean]
	if !ok {
		return false
	}
	sess.lastSeenAt = now
	return true
}

func (s *mcpHTTPSessionStore) attachSub(sessionID string, subID uint64, sub *mcpNotifySub) bool {
	clean := strings.TrimSpace(sessionID)
	if clean == "" {
		return true
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	sess, ok := s.sessions[clean]
	if !ok {
		return false
	}
	sess.lastSeenAt = now
	sess.subs[subID] = sub
	return true
}

func (s *mcpHTTPSessionStore) detachSub(sessionID string, subID uint64) {
	clean := strings.TrimSpace(sessionID)
	if clean == "" {
		return
	}
	s.mu.Lock()
	if sess, ok := s.sessions[clean]; ok {
		delete(sess.subs, subID)
	}
	s.mu.Unlock()
}

func (s *mcpHTTPSessionStore) delete(id string) bool {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false
	}
	s.mu.Lock()
	sess, ok := s.sessions[clean]
	var onDelete func(string)
	if ok {
		for sid, sub := range sess.subs {
			sub.close()
			delete(sess.subs, sid)
		}
		delete(s.sessions, clean)
		onDelete = s.onDelete
	}
	s.mu.Unlock()
	if ok && onDelete != nil {
		onDelete(clean)
	}
	return ok
}

func (s *mcpHTTPSessionStore) clear() {
	s.mu.Lock()
	for id, sess := range s.sessions {
		for sid, sub := range sess.subs {
			sub.close()
			delete(sess.subs, sid)
		}
		delete(s.sessions, id)
	}
	s.mu.Unlock()
}

func mcpWantsSSEResponse(accept string) bool {
	return mcpcore.WantsSSEResponse(accept)
}

func writeMCPSSEMessage(w http.ResponseWriter, v any) error {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return errors.New("streaming unsupported")
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(mcpcore.FormatSSEMessage(mcpcore.SSEEvent{Event: "message", Data: raw})); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (h *mcpHubState) ensureReplay() *mcpcore.SSEReplayRing {
	h.mu.Lock()
	if h.replay == nil {
		h.replay = mcpcore.NewSSEReplayRing(mcpcore.DefaultReplayRingSize)
	}
	r := h.replay
	h.mu.Unlock()
	return r
}

func (h *mcpHubState) ensureResSubsLocked() *mcpcore.ResourceSubTracker {
	if h.resSubs == nil {
		h.resSubs = mcpcore.NewResourceSubTracker()
	}
	return h.resSubs
}

func (h *mcpHubState) ensureResSubs() *mcpcore.ResourceSubTracker {
	h.mu.Lock()
	rs := h.ensureResSubsLocked()
	h.mu.Unlock()
	return rs
}

func (h *mcpHubState) ensureSessions() *mcpHTTPSessionStore {
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = newMCPHTTPSessionStore(defaultMCPSessionTTL)
		h.sessions.setOnDelete(h.ensureResSubsLocked().DeleteSession)
	}
	s := h.sessions
	h.mu.Unlock()
	return s
}

func (h *mcpHubState) subscribeNotifyForSession(sessionID string) (<-chan mcpNotification, func(), error) {
	_, ch, cancel, err := h.subscribeNotifyWithKey(sessionID)
	return ch, cancel, err
}

func (h *mcpHubState) subscribeNotifyWithKey(sessionID string) (string, <-chan mcpNotification, func(), error) {
	if h == nil {
		return "", nil, nil, errors.New("mcp hub unavailable")
	}
	resSubs := h.ensureResSubs()
	subKey, isStateless := resSubs.ResolveConnKey(sessionID)
	h.mu.Lock()
	if h.notifySubs == nil {
		h.notifySubs = make(map[uint64]*mcpNotifySub)
	}
	if len(h.notifySubs) >= maxInProcessMCPNotifySubs {
		h.mu.Unlock()
		return "", nil, nil, errors.New("too many mcp event subscribers")
	}
	h.notifySeq++
	id := h.notifySeq
	sub := &mcpNotifySub{sessionID: subKey, ch: make(chan mcpNotification, inProcessMCPNotifyQueueSize)}
	h.notifySubs[id] = sub
	h.mu.Unlock()

	if !isStateless {
		if !h.ensureSessions().attachSub(subKey, id, sub) {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.close()
			}
			h.mu.Unlock()
			return "", nil, nil, errors.New("mcp session not found")
		}
	}

	var once sync.Once
	return subKey, sub.ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.close()
			}
			sessions := h.sessions
			rs := h.resSubs
			h.mu.Unlock()
			if isStateless {
				if rs != nil {
					rs.DeleteSession(subKey)
				}
			} else if sessions != nil {
				sessions.detachSub(subKey, id)
			}
		})
	}, nil
}

func (a *App) serveInProcessMCPSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	h := a.mcpHub()
	sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
	if sessID != "" {
		if !h.ensureSessions().touch(sessID) {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
	}
	subKey, ch, cancel, err := h.subscribeNotifyWithKey(sessID)
	if err != nil {
		status := http.StatusServiceUnavailable
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer cancel()

	// Clear the server-level WriteTimeout so SSE remains open until client disconnect or shutdown.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	if sessID != "" {
		w.Header().Set(MCPSessionHeader, sessID)
	}
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	resSubs := h.ensureResSubs()
	var maxReplayed uint64
	if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
		for _, ev := range h.ensureReplay().Since(lastID) {
			if ev.Seq > maxReplayed {
				maxReplayed = ev.Seq
			}
			if uri := mcpcore.ExtractNotificationURI(ev.Data); uri != "" && strings.Contains(string(ev.Data), MCPNotifyResourcesUpdated) {
				if !resSubs.ShouldDeliver(subKey, uri) {
					continue
				}
			}
			if _, err := w.Write(mcpcore.FormatSSEMessage(ev)); err != nil { //nolint:gosec // G705: text/event-stream JSON payload with X-Content-Type-Options: nosniff
				return
			}
			flusher.Flush()
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case note, ok := <-ch:
			if !ok {
				return
			}
			if maxReplayed > 0 && note.seq > 0 && note.seq <= maxReplayed {
				continue
			}
			raw := note.raw
			if len(raw) == 0 {
				var err error
				raw, err = json.Marshal(note)
				if err != nil {
					continue
				}
			}
			frame := mcpcore.FormatSSEMessage(mcpcore.SSEEvent{
				Seq:   note.seq,
				ID:    note.eventID,
				Event: "message",
				Data:  raw,
			})
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
