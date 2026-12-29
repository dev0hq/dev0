package daemon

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

	maxMCPSessions    = 64
	defaultSessionTTL = 30 * time.Minute
	mcpSessionIDBytes = 16
)

// SupportedMCPProtocolVersions returns the Streamable HTTP MCP protocol revisions accepted by dev0d v10.
func SupportedMCPProtocolVersions() []string {
	return []string{MCPProtocolVersionV5, MCPProtocolVersionV4, MCPProtocolVersionLegacy}
}

type mcpSessionSub struct {
	sessionID string
	ch        chan mcpHubNotification
	closeOnce sync.Once
}

func (s *mcpSessionSub) send(note mcpHubNotification) bool {
	var sent bool
	defer func() { _ = recover() }()
	select {
	case s.ch <- note:
		sent = true
	default:
	}
	return sent
}

func (s *mcpSessionSub) close() {
	s.closeOnce.Do(func() { close(s.ch) })
}

type mcpSession struct {
	id         string
	protocol   string
	createdAt  time.Time
	lastSeenAt time.Time
	subs       map[uint64]*mcpSessionSub
}

// mcpSessionStore manages bounded, idle-expiring Streamable HTTP MCP sessions.
type mcpSessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[string]*mcpSession
	onDelete func(sessionID string)
}

func (s *mcpSessionStore) setOnDelete(fn func(sessionID string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onDelete = fn
	s.mu.Unlock()
}

func newMCPSessionStore(ttl time.Duration) *mcpSessionStore {
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	return &mcpSessionStore{
		ttl:      ttl,
		sessions: make(map[string]*mcpSession),
	}
}

func negotiateMCPProtocolVersion(rawParams json.RawMessage) string {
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

func generateMCPSessionID() (string, error) {
	var b [mcpSessionIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func (s *mcpSessionStore) pruneLocked(now time.Time) {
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

func (s *mcpSessionStore) create(protocol string) (string, error) {
	id, err := generateMCPSessionID()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if len(s.sessions) >= maxMCPSessions {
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
	s.sessions[id] = &mcpSession{
		id:         id,
		protocol:   protocol,
		createdAt:  now,
		lastSeenAt: now,
		subs:       make(map[uint64]*mcpSessionSub),
	}
	return id, nil
}

func (s *mcpSessionStore) touch(id string) bool {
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

func (s *mcpSessionStore) attachSub(sessionID string, subID uint64, sub *mcpSessionSub) bool {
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

func (s *mcpSessionStore) detachSub(sessionID string, subID uint64) {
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

func (s *mcpSessionStore) delete(id string) bool {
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

func (s *mcpSessionStore) clear() {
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

func (s *mcpSessionStore) count() int {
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

func wantsSSEResponse(accept string) bool {
	return mcpcore.WantsSSEResponse(accept)
}

func writeHubSSEMessage(w http.ResponseWriter, v any) error {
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
	frame := mcpcore.FormatSSEMessage(mcpcore.SSEEvent{Event: "message", Data: raw})
	if _, err := w.Write(frame); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}

// SetOwned updates whether dev0d owns the MCP Hub live (used by daemon.config.reload).
// Toggling ownership off while running stops the hub cleanly and denies pending approvals.
func (m *MCPHubV3) SetOwned(own bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.owned = own
	running := m.running
	m.mu.Unlock()
	if !own && running {
		_ = m.Stop()
	}
}

// StatusV4 returns MCPHubV4Status including the active Streamable HTTP protocol version and session count.
func (m *MCPHubV3) StatusV4() MCPHubV4Status {
	st := m.Status()
	return MCPHubV4Status{
		MCPDaemonStatus: st,
		ProtocolVersion: MCPProtocolVersionV5,
		ActiveSessions:  m.sessions.count(),
	}
}

func (m *MCPHubV3) ensureSessions() *mcpSessionStore {
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = newMCPSessionStore(defaultSessionTTL)
		m.sessions.setOnDelete(m.ensureResSubsLocked().DeleteSession)
	}
	s := m.sessions
	m.mu.Unlock()
	return s
}

func (m *MCPHubV3) ensureReplay() *mcpcore.SSEReplayRing {
	m.mu.Lock()
	if m.replay == nil {
		m.replay = mcpcore.NewSSEReplayRing(mcpcore.DefaultReplayRingSize)
	}
	r := m.replay
	m.mu.Unlock()
	return r
}

func (m *MCPHubV3) ensureResSubsLocked() *mcpcore.ResourceSubTracker {
	if m.resSubs == nil {
		m.resSubs = mcpcore.NewResourceSubTracker()
	}
	return m.resSubs
}

func (m *MCPHubV3) ensureResSubs() *mcpcore.ResourceSubTracker {
	m.mu.Lock()
	rs := m.ensureResSubsLocked()
	m.mu.Unlock()
	return rs
}

func (m *MCPHubV3) isKnownResourceURI(uri string) bool {
	if m.backend != nil {
		for _, r := range m.backend.ListResources() {
			if r.URI == uri {
				return true
			}
		}
	}
	return mcpcore.IsKnownResourceURI(uri)
}

func (m *MCPHubV3) closeSubByID(sessionID string, subID uint64) {
	m.mu.Lock()
	if cur, ok := m.subs[subID]; ok {
		delete(m.subs, subID)
		cur.close()
	}
	m.mu.Unlock()
	if sessionID != "" && m.sessions != nil {
		m.sessions.detachSub(sessionID, subID)
	}
}

func (m *MCPHubV3) subscribeNotifyForSession(sessionID string) (<-chan mcpHubNotification, func(), error) {
	m.mu.Lock()
	if len(m.subs) >= maxMCPHubNotifySubs {
		m.mu.Unlock()
		return nil, nil, errors.New("too many mcp event subscribers")
	}
	m.subSeq++
	id := m.subSeq
	sub := &mcpSessionSub{sessionID: strings.TrimSpace(sessionID), ch: make(chan mcpHubNotification, mcpHubNotifyQueueSize)}
	m.subs[id] = sub
	m.mu.Unlock()

	if sessionID != "" {
		if !m.ensureSessions().attachSub(sessionID, id, sub) {
			m.mu.Lock()
			if cur, ok := m.subs[id]; ok {
				delete(m.subs, id)
				cur.close()
			}
			m.mu.Unlock()
			return nil, nil, errors.New("mcp session not found")
		}
	}

	var once sync.Once
	return sub.ch, func() {
		once.Do(func() {
			m.closeSubByID(sessionID, id)
		})
	}, nil
}

func (m *MCPHubV3) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
	if sessID == "" {
		http.Error(w, "missing "+MCPSessionHeader+" header", http.StatusBadRequest)
		return
	}
	if !m.ensureSessions().delete(sessID) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
