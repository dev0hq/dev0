package app

import (
	"encoding/json"
	"errors"
	"sync"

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

	maxInProcessMCPSessions     = mcpcore.DefaultMaxSessions
	defaultMCPSessionTTL        = mcpcore.DefaultSessionTTL
	maxInProcessMCPNotifySubs   = 32
	inProcessMCPNotifyQueueSize = 32
)

func negotiateAppMCPProtocolVersion(rawParams json.RawMessage) string {
	return mcpcore.NegotiateProtocolVersion(rawParams)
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

func (h *mcpHubState) ensureSessions() *mcpcore.SessionStore {
	h.mu.Lock()
	if h.sessions == nil {
		h.sessions = mcpcore.NewSessionStore(defaultMCPSessionTTL, maxInProcessMCPSessions)
		h.sessions.SetOnDelete(h.ensureResSubsLocked().DeleteSession)
	}
	s := h.sessions
	h.mu.Unlock()
	return s
}

func (h *mcpHubState) subscribeNotifyForSession(sessionID string) (<-chan mcpcore.Notification, func(), error) {
	_, ch, cancel, err := h.subscribeNotifyWithKey(sessionID)
	return ch, cancel, err
}

func (h *mcpHubState) subscribeNotifyWithKey(sessionID string) (string, <-chan mcpcore.Notification, func(), error) {
	if h == nil {
		return "", nil, nil, errors.New("mcp hub unavailable")
	}
	resSubs := h.ensureResSubs()
	subKey, isStateless := resSubs.ResolveConnKey(sessionID)
	h.mu.Lock()
	if h.notifySubs == nil {
		h.notifySubs = make(map[uint64]*mcpcore.NotifySub)
	}
	if len(h.notifySubs) >= maxInProcessMCPNotifySubs {
		h.mu.Unlock()
		return "", nil, nil, errors.New("too many mcp event subscribers")
	}
	h.notifySeq++
	id := h.notifySeq
	sub := &mcpcore.NotifySub{
		SessionID: subKey,
		Ch:        make(chan mcpcore.Notification, inProcessMCPNotifyQueueSize),
	}
	h.notifySubs[id] = sub
	h.mu.Unlock()

	if !isStateless {
		if !h.ensureSessions().AttachSub(subKey, id, sub) {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.Close()
			}
			h.mu.Unlock()
			return "", nil, nil, errors.New("mcp session not found")
		}
	}

	var once sync.Once
	return subKey, sub.Ch, func() {
		once.Do(func() {
			h.mu.Lock()
			if cur, ok := h.notifySubs[id]; ok {
				delete(h.notifySubs, id)
				cur.Close()
			}
			sessions := h.sessions
			rs := h.resSubs
			h.mu.Unlock()
			if isStateless {
				if rs != nil {
					rs.DeleteSession(subKey)
				}
			} else if sessions != nil {
				sessions.DetachSub(subKey, id)
			}
		})
	}, nil
}

func (h *mcpHubState) subscribeCoreNotify(sessionID string) (string, <-chan mcpcore.Notification, func(), error) {
	return h.subscribeNotifyWithKey(sessionID)
}
