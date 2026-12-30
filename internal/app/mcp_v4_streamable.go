package app

import (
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
	MCPProtocolVersionV5 = mcpcore.ProtocolVersionV5
	// MCPProtocolVersionV4 is the MCP Streamable HTTP 2025-03-26 protocol revision.
	MCPProtocolVersionV4 = mcpcore.ProtocolVersionV4
	// MCPProtocolVersionLegacy is the legacy 2024-11-05 MCP protocol revision retained for negotiation.
	MCPProtocolVersionLegacy = mcpcore.ProtocolVersionLegacy
	// MCPSessionHeader is the standard Streamable HTTP session identifier header.
	MCPSessionHeader = mcpcore.SessionHeader

	maxInProcessMCPSessions = mcpcore.DefaultMaxSessions
	defaultMCPSessionTTL    = mcpcore.DefaultSessionTTL
)

type mcpNotifySub struct {
	sessionID string
	ch        chan mcpNotification
	closeOnce sync.Once
	core      *mcpcore.NotifySub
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
	s.closeOnce.Do(func() {
		close(s.ch)
		if s.core != nil {
			s.core.Close()
		}
	})
}

type mcpHTTPSessionStore struct {
	core *mcpcore.SessionStore
}

func newMCPHTTPSessionStore(ttl time.Duration) *mcpHTTPSessionStore {
	return &mcpHTTPSessionStore{core: mcpcore.NewSessionStore(ttl, maxInProcessMCPSessions)}
}

func (s *mcpHTTPSessionStore) setOnDelete(fn func(sessionID string)) {
	if s != nil && s.core != nil {
		s.core.SetOnDelete(fn)
	}
}

func negotiateAppMCPProtocolVersion(rawParams json.RawMessage) string {
	return mcpcore.NegotiateProtocolVersion(rawParams)
}

func (s *mcpHTTPSessionStore) create(protocol string) (string, error) {
	return s.core.Create(protocol)
}

func (s *mcpHTTPSessionStore) touch(id string) bool {
	return s.core.Touch(id)
}

func (s *mcpHTTPSessionStore) attachSub(sessionID string, subID uint64, sub *mcpNotifySub) bool {
	if sub == nil {
		return s.core.AttachSub(sessionID, subID, nil)
	}
	if sub.core == nil {
		sub.core = &mcpcore.NotifySub{
			SessionID: sub.sessionID,
			Ch:        make(chan mcpcore.Notification),
		}
	}
	return s.core.AttachSub(sessionID, subID, sub.core)
}

func (s *mcpHTTPSessionStore) detachSub(sessionID string, subID uint64) {
	s.core.DetachSub(sessionID, subID)
}

func (s *mcpHTTPSessionStore) delete(id string) bool {
	return s.core.Delete(id)
}

func (s *mcpHTTPSessionStore) clear() {
	s.core.Clear()
}

func mcpWantsSSEResponse(accept string) bool {
	return mcpcore.WantsSSEResponse(accept)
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
	sub := &mcpNotifySub{
		sessionID: subKey,
		ch:        make(chan mcpNotification, inProcessMCPNotifyQueueSize),
	}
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

func (h *mcpHubState) subscribeCoreNotify(sessionID string) (string, <-chan mcpcore.Notification, func(), error) {
	subKey, src, cancelSrc, err := h.subscribeNotifyWithKey(sessionID)
	if err != nil {
		return "", nil, nil, err
	}
	out := make(chan mcpcore.Notification, inProcessMCPNotifyQueueSize)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case note, ok := <-src:
				if !ok {
					return
				}
				mapped := mcpcore.Notification{
					JSONRPC: note.JSONRPC,
					Method:  note.Method,
					Params:  note.Params,
					Seq:     note.seq,
					EventID: note.eventID,
					Raw:     note.raw,
				}
				select {
				case out <- mapped:
				case <-done:
					return
				}
			}
		}
	}()
	return subKey, out, func() {
		select {
		case <-done:
		default:
			close(done)
		}
		cancelSrc()
	}, nil
}

func (a *App) serveInProcessMCPSSE(w http.ResponseWriter, r *http.Request) {
	h := a.mcpHub()
	handler := mcpcore.StreamableHTTPHandler(mcpcore.StreamableHTTPConfig{
		Token:              "internal",
		Sessions:           h.ensureSessions().core,
		Replay:             h.ensureReplay(),
		ResSubs:            h.ensureResSubs(),
		Subscribe:          h.subscribeCoreNotify,
		ClearWriteDeadline: true,
	})
	clone := r.Clone(r.Context())
	clone.Method = http.MethodGet
	clone.RemoteAddr = "127.0.0.1:0"
	clone.Host = "127.0.0.1"
	clone.Header = r.Header.Clone()
	clone.Header.Set("Authorization", "Bearer internal")
	clone.Header.Set("Accept", "text/event-stream")
	if clean := strings.TrimSpace(r.Header.Get(MCPSessionHeader)); clean != "" {
		clone.Header.Set(MCPSessionHeader, clean)
	}
	clone.Header.Del("Origin")
	handler.ServeHTTP(w, clone)
}
