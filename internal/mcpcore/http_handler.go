package mcpcore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// ProtocolVersionV5 is the MCP Streamable HTTP 2025-06-18 protocol revision.
	ProtocolVersionV5 = "2025-06-18"
	// ProtocolVersionV4 is the MCP Streamable HTTP 2025-03-26 protocol revision.
	ProtocolVersionV4 = "2025-03-26"
	// ProtocolVersionLegacy is the legacy 2024-11-05 MCP protocol revision retained for negotiation.
	ProtocolVersionLegacy = "2024-11-05"
	// SessionHeader is the standard Streamable HTTP session identifier header.
	SessionHeader = "Mcp-Session-Id"

	// NotifyToolsListChanged notifies MCP clients that the tool catalog changed.
	NotifyToolsListChanged = "notifications/tools/list_changed"
	// NotifyResourcesUpdated notifies MCP clients that a subscribed resource changed.
	NotifyResourcesUpdated = "notifications/resources/updated"

	// DefaultMaxHTTPBodyBytes caps JSON-RPC HTTP POST bodies at 1 MiB.
	DefaultMaxHTTPBodyBytes = 1 << 20
	// DefaultMaxSessions caps concurrent Streamable HTTP sessions.
	DefaultMaxSessions = 64
	// DefaultSessionTTL bounds idle Streamable HTTP session lifetimes.
	DefaultSessionTTL = 30 * time.Minute
	// DefaultSessionIDBytes is the entropy size (16 bytes -> 32 hex chars) of generated session IDs.
	DefaultSessionIDBytes = 16
)

// SupportedProtocolVersions returns the Streamable HTTP MCP protocol revisions accepted.
func SupportedProtocolVersions() []string {
	return []string{ProtocolVersionV5, ProtocolVersionV4, ProtocolVersionLegacy}
}

// NegotiateProtocolVersion picks a supported MCP protocol version from initialize params.
func NegotiateProtocolVersion(rawParams json.RawMessage) string {
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if len(rawParams) > 0 && json.Unmarshal(rawParams, &p) == nil {
		switch strings.TrimSpace(p.ProtocolVersion) {
		case ProtocolVersionLegacy:
			return ProtocolVersionLegacy
		case ProtocolVersionV4:
			return ProtocolVersionV4
		case ProtocolVersionV5:
			return ProtocolVersionV5
		}
	}
	return ProtocolVersionV5
}

// Notification represents a single JSON-RPC 2.0 server-to-client notification for SSE delivery.
type Notification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	Seq     uint64          `json:"-"`
	EventID string          `json:"-"`
	Raw     []byte          `json:"-"`
}

// NotifySub delivers SSE notifications to a single subscriber channel safely.
type NotifySub struct {
	SessionID string
	Ch        chan Notification
	closeOnce sync.Once
}

// Send attempts a non-blocking send of note; returns false if full or closed.
func (s *NotifySub) Send(note Notification) bool {
	var sent bool
	defer func() { _ = recover() }()
	select {
	case s.Ch <- note:
		sent = true
	default:
	}
	return sent
}

// Close closes the subscriber channel at most once.
func (s *NotifySub) Close() {
	s.closeOnce.Do(func() { close(s.Ch) })
}

type httpSession struct {
	id         string
	protocol   string
	createdAt  time.Time
	lastSeenAt time.Time
	subs       map[uint64]*NotifySub
}

// SessionStore manages bounded, idle-expiring Streamable HTTP MCP sessions.
type SessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	max      int
	sessions map[string]*httpSession
	onDelete func(sessionID string)
}

// NewSessionStore constructs a bounded SessionStore with idle expiration.
func NewSessionStore(ttl time.Duration, maxSessions int) *SessionStore {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}
	return &SessionStore{
		ttl:      ttl,
		max:      maxSessions,
		sessions: make(map[string]*httpSession),
	}
}

// SetOnDelete registers a callback invoked whenever a session is pruned, evicted, or deleted.
func (s *SessionStore) SetOnDelete(fn func(sessionID string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onDelete = fn
	s.mu.Unlock()
}

func (s *SessionStore) pruneLocked(now time.Time) []string {
	var deleted []string
	for id, sess := range s.sessions {
		if now.Sub(sess.lastSeenAt) >= s.ttl {
			for sid, sub := range sess.subs {
				sub.Close()
				delete(sess.subs, sid)
			}
			delete(s.sessions, id)
			deleted = append(deleted, id)
		}
	}
	return deleted
}

func (s *SessionStore) notifyDeleted(fn func(string), ids []string) {
	if fn == nil {
		return
	}
	for _, id := range ids {
		fn(id)
	}
}

// Create generates a new session ID for protocol, pruning expired sessions and evicting oldest if full.
func (s *SessionStore) Create(protocol string) (string, error) {
	var b [DefaultSessionIDBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])
	now := time.Now().UTC()
	s.mu.Lock()
	deleted := s.pruneLocked(now)
	if len(s.sessions) >= s.max {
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
					sub.Close()
					delete(old.subs, sid)
				}
			}
			delete(s.sessions, oldestID)
			deleted = append(deleted, oldestID)
		}
	}
	s.sessions[id] = &httpSession{
		id:         id,
		protocol:   protocol,
		createdAt:  now,
		lastSeenAt: now,
		subs:       make(map[uint64]*NotifySub),
	}
	onDelete := s.onDelete
	s.mu.Unlock()
	s.notifyDeleted(onDelete, deleted)
	return id, nil
}

// Touch refreshes lastSeenAt for id; returns false if unknown or expired.
func (s *SessionStore) Touch(id string) bool {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false
	}
	now := time.Now().UTC()
	s.mu.Lock()
	deleted := s.pruneLocked(now)
	sess, ok := s.sessions[clean]
	if ok {
		sess.lastSeenAt = now
	}
	onDelete := s.onDelete
	s.mu.Unlock()
	s.notifyDeleted(onDelete, deleted)
	return ok
}

// AttachSub associates a subscriber channel with sessionID so deleting the session closes it.
func (s *SessionStore) AttachSub(sessionID string, subID uint64, sub *NotifySub) bool {
	clean := strings.TrimSpace(sessionID)
	if clean == "" {
		return true
	}
	now := time.Now().UTC()
	s.mu.Lock()
	deleted := s.pruneLocked(now)
	sess, ok := s.sessions[clean]
	if ok {
		sess.lastSeenAt = now
		sess.subs[subID] = sub
	}
	onDelete := s.onDelete
	s.mu.Unlock()
	s.notifyDeleted(onDelete, deleted)
	return ok
}

// DetachSub removes a subscriber association from sessionID.
func (s *SessionStore) DetachSub(sessionID string, subID uint64) {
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

// Delete terminates sessionID and closes any attached SSE streams.
func (s *SessionStore) Delete(id string) bool {
	clean := strings.TrimSpace(id)
	if clean == "" {
		return false
	}
	s.mu.Lock()
	sess, ok := s.sessions[clean]
	var onDelete func(string)
	if ok {
		for sid, sub := range sess.subs {
			sub.Close()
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

// Clear removes all sessions and closes attached subscriber streams.
func (s *SessionStore) Clear() {
	s.mu.Lock()
	for id, sess := range s.sessions {
		for sid, sub := range sess.subs {
			sub.Close()
			delete(sess.subs, sid)
		}
		delete(s.sessions, id)
	}
	s.mu.Unlock()
}

// Count returns the number of live non-expired sessions.
func (s *SessionStore) Count() int {
	if s == nil {
		return 0
	}
	now := time.Now().UTC()
	s.mu.Lock()
	deleted := s.pruneLocked(now)
	n := len(s.sessions)
	onDelete := s.onDelete
	s.mu.Unlock()
	s.notifyDeleted(onDelete, deleted)
	return n
}

// SessionOps abstracts session create/touch/delete so callers can supply either SessionStore
// directly or an adapter over an existing session table.
type SessionOps struct {
	Create func(protocol string) (string, error)
	Touch  func(id string) bool
	Delete func(id string) bool
}

// StreamableHTTPConfig configures the shared Streamable HTTP MCP handler.
type StreamableHTTPConfig struct {
	Token              string
	MaxBodyBytes       int64
	Sessions           *SessionStore
	SessionOps         SessionOps
	Replay             *SSEReplayRing
	ResSubs            *ResourceSubTracker
	ProcessFrame       func(ctx context.Context, body []byte, token, sessionID string) (resp any, isNotify bool, status int)
	Subscribe          func(sessionID string) (subKey string, ch <-chan Notification, cancel func(), err error)
	OnAuthDenied       func(reason string)
	ClearWriteDeadline bool
}

func (c StreamableHTTPConfig) sessionOps() SessionOps {
	ops := c.SessionOps
	if ops.Create == nil && c.Sessions != nil {
		ops.Create = c.Sessions.Create
	}
	if ops.Touch == nil && c.Sessions != nil {
		ops.Touch = c.Sessions.Touch
	}
	if ops.Delete == nil && c.Sessions != nil {
		ops.Delete = c.Sessions.Delete
	}
	return ops
}

// StreamableHTTPHandler implements the unified MCP Streamable HTTP transport (GET/POST/DELETE)
// with loopback/Host/Origin/Bearer defense, session lifecycle, Accept q= negotiation,
// Last-Event-ID replay, and per-session resource subscription filtering.
func StreamableHTTPHandler(cfg StreamableHTTPConfig) http.Handler {
	tokenValid := strings.TrimSpace(cfg.Token) != ""
	expected := []byte(cfg.Token)
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = DefaultMaxHTTPBodyBytes
	}
	deny := func(reason string) {
		if cfg.OnAuthDenied != nil {
			cfg.OnAuthDenied(reason)
		}
	}
	ops := cfg.sessionOps()

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		if !IsLoopbackRemoteAddr(r.RemoteAddr) {
			deny("rejected non-loopback client")
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := ValidateLoopbackHostOrigin(r); err != nil {
			deny(err.Error())
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if !tokenValid {
			deny("missing server bearer token")
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		presented, ok := ParseBearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
			deny("unauthorized bearer token")
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		switch r.Method {
		case http.MethodGet:
			if !WantsSSEResponse(r.Header.Get("Accept")) {
				w.Header().Set("Allow", "GET, POST, DELETE")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			serveStreamableSSE(w, r, cfg, ops)
			return
		case http.MethodDelete:
			sessID := strings.TrimSpace(r.Header.Get(SessionHeader))
			if sessID == "" {
				http.Error(w, "missing "+SessionHeader+" header", http.StatusBadRequest)
				return
			}
			if ops.Delete == nil || !ops.Delete(sessID) {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		case http.MethodPost:
		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		defer func() { _ = r.Body.Close() }()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		body = bytes.TrimSpace(body)
		if len(body) == 0 {
			WriteJSON(w, http.StatusBadRequest, map[string]any{
				"jsonrpc": "2.0",
				"id":      nil,
				"error":   map[string]any{"code": -32700, "message": "parse error"},
			})
			return
		}

		sessID := strings.TrimSpace(r.Header.Get(SessionHeader))
		var peek struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		_ = json.Unmarshal(body, &peek)
		if peek.Method == "initialize" {
			if ops.Create != nil {
				proto := NegotiateProtocolVersion(peek.Params)
				if newID, sErr := ops.Create(proto); sErr == nil {
					sessID = newID
					w.Header().Set(SessionHeader, newID)
				}
			}
		} else if sessID != "" {
			if ops.Touch != nil && !ops.Touch(sessID) {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.Header().Set(SessionHeader, sessID)
		}

		if cfg.ProcessFrame == nil {
			WriteJSON(w, http.StatusInternalServerError, map[string]any{
				"jsonrpc": "2.0",
				"id":      nil,
				"error":   map[string]any{"code": -32603, "message": "mcp handler unavailable"},
			})
			return
		}
		resp, notify, status := cfg.ProcessFrame(r.Context(), body, cfg.Token, sessID)
		if notify {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if WantsSSEResponse(r.Header.Get("Accept")) {
			if err := WriteSSEMessage(w, resp); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		if status == 0 {
			status = http.StatusOK
		}
		WriteJSON(w, status, resp)
	})
}

func serveStreamableSSE(w http.ResponseWriter, r *http.Request, cfg StreamableHTTPConfig, ops SessionOps) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sessID := strings.TrimSpace(r.Header.Get(SessionHeader))
	if sessID != "" && ops.Touch != nil && !ops.Touch(sessID) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if cfg.Subscribe == nil {
		http.Error(w, "streaming unsupported", http.StatusServiceUnavailable)
		return
	}
	subKey, ch, cancel, err := cfg.Subscribe(sessID)
	if err != nil {
		status := http.StatusServiceUnavailable
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer cancel()

	if cfg.ClearWriteDeadline {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	if sessID != "" {
		w.Header().Set(SessionHeader, sessID)
	}
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	var maxReplayed uint64
	if cfg.Replay != nil {
		if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
			for _, ev := range cfg.Replay.Since(lastID) {
				if ev.Seq > maxReplayed {
					maxReplayed = ev.Seq
				}
				if cfg.ResSubs != nil {
					if uri := ExtractNotificationURI(ev.Data); uri != "" && strings.Contains(string(ev.Data), NotifyResourcesUpdated) {
						if !cfg.ResSubs.ShouldDeliver(subKey, uri) {
							continue
						}
					}
				}
				if _, err := w.Write(FormatSSEMessage(ev)); err != nil { //nolint:gosec // G705: text/event-stream JSON payload with X-Content-Type-Options: nosniff
					return
				}
				flusher.Flush()
			}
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
			if maxReplayed > 0 && note.Seq > 0 && note.Seq <= maxReplayed {
				continue
			}
			raw := note.Raw
			if len(raw) == 0 {
				var mErr error
				raw, mErr = json.Marshal(note)
				if mErr != nil {
					continue
				}
			}
			frame := FormatSSEMessage(SSEEvent{
				Seq:   note.Seq,
				ID:    note.EventID,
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

// IsLoopbackRemoteAddr reports whether remoteAddr resolves strictly to 127.0.0.1 or ::1.
func IsLoopbackRemoteAddr(remoteAddr string) bool {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return false
	}
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}

// IsLoopbackHostHeader reports whether rawHost names localhost, 127.0.0.1, or ::1 (with optional valid port).
func IsLoopbackHostHeader(rawHost string) bool {
	raw := strings.TrimSpace(rawHost)
	if raw == "" {
		return false
	}
	host := raw
	if h, portStr, err := net.SplitHostPort(raw); err == nil {
		port, pErr := strconv.Atoi(portStr)
		if pErr != nil || port < 1 || port > 65535 {
			return false
		}
		host = h
	} else if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = raw[1 : len(raw)-1]
	} else if strings.Count(raw, ":") == 1 {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}

// ValidateLoopbackHostOrigin enforces loopback-only Host and optional Origin headers.
func ValidateLoopbackHostOrigin(r *http.Request) error {
	if !IsLoopbackHostHeader(r.Host) {
		return errors.New("rejected non-loopback Host header")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return nil
	}
	if strings.EqualFold(origin, "null") {
		return errors.New("rejected null Origin header")
	}
	u, err := url.Parse(origin)
	if err != nil || u.User != nil {
		return errors.New("rejected malformed Origin header")
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return errors.New("rejected Origin scheme")
	}
	if !IsLoopbackHostHeader(u.Host) {
		return errors.New("rejected non-loopback Origin header")
	}
	return nil
}

// ParseBearerToken extracts a non-empty Bearer token from an Authorization header.
func ParseBearerToken(authHeader string) (string, bool) {
	const prefix = "Bearer "
	if len(authHeader) <= len(prefix) || !strings.EqualFold(authHeader[:len(prefix)], prefix) {
		return "", false
	}
	tok := authHeader[len(prefix):]
	if strings.TrimSpace(tok) == "" {
		return "", false
	}
	return tok, true
}

// WriteJSON writes a JSON response with Content-Type: application/json and status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// WriteSSEMessage writes a single JSON-RPC payload as a text/event-stream message frame.
func WriteSSEMessage(w http.ResponseWriter, v any) error {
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
	if _, err := w.Write(FormatSSEMessage(SSEEvent{Event: "message", Data: raw})); err != nil {
		return err
	}
	flusher.Flush()
	return nil
}
