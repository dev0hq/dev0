package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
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
		}
	}
	return MCPProtocolVersionV4
}

func (s *mcpHTTPSessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.sessions {
		if now.Sub(sess.lastSeenAt) >= s.ttl {
			for sid, sub := range sess.subs {
				sub.close()
				delete(sess.subs, sid)
			}
			delete(s.sessions, id)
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
	if ok {
		for sid, sub := range sess.subs {
			sub.close()
			delete(sess.subs, sid)
		}
		delete(s.sessions, clean)
	}
	s.mu.Unlock()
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

func (s *mcpHTTPSessionStore) count() int {
	if s == nil {
		return 0
	}
	now := time.Now().UTC()
	s.mu.Lock()
	s.pruneLocked(now)
	n := len(s.sessions)
	s.mu.Unlock()
	return n
}

func mcpWantsSSEResponse(accept string) bool {
	lower := strings.ToLower(accept)
	if !strings.Contains(lower, "text/event-stream") {
		return false
	}
	if !strings.Contains(lower, "application/json") {
		return true
	}
	return strings.Index(lower, "text/event-stream") < strings.Index(lower, "application/json")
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
	if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

func (h *mcpHubState) ensureSessions() *mcpHTTPSessionStore {
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = newMCPHTTPSessionStore(defaultMCPSessionTTL)
	}
	s := h.sessions
	h.mu.Unlock()
	return s
}

func (h *mcpHubState) subscribeNotifyForSession(sessionID string) (<-chan mcpNotification, func(), error) {
	if h == nil {
		return nil, nil, errors.New("mcp hub unavailable")
	}
	h.mu.Lock()
	if h.notifySubs == nil {
		h.notifySubs = make(map[uint64]*mcpNotifySub)
	}
	if len(h.notifySubs) >= maxInProcessMCPNotifySubs {
		h.mu.Unlock()
		return nil, nil, errors.New("too many mcp event subscribers")
	}
	h.notifySeq++
	id := h.notifySeq
	sub := &mcpNotifySub{ch: make(chan mcpNotification, inProcessMCPNotifyQueueSize)}
	h.notifySubs[id] = sub
	h.mu.Unlock()

	if sessionID != "" {
		if !h.ensureSessions().attachSub(sessionID, id, sub) {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.close()
			}
			h.mu.Unlock()
			return nil, nil, errors.New("mcp session not found")
		}
	}

	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.close()
			}
			h.mu.Unlock()
			if sessionID != "" && h.sessions != nil {
				h.sessions.detachSub(sessionID, id)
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
	ch, cancel, err := h.subscribeNotifyForSession(sessID)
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

	for {
		select {
		case <-r.Context().Done():
			return
		case note, ok := <-ch:
			if !ok {
				return
			}
			raw, err := json.Marshal(note)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", raw); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
