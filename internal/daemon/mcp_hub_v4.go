package daemon

import (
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

	maxMCPSessions    = mcpcore.DefaultMaxSessions
	defaultSessionTTL = mcpcore.DefaultSessionTTL
)

// SupportedMCPProtocolVersions returns the Streamable HTTP MCP protocol revisions accepted by dev0d.
func SupportedMCPProtocolVersions() []string {
	return mcpcore.SupportedProtocolVersions()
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
		ActiveSessions:  m.sessions.Count(),
	}
}

func (m *MCPHubV3) ensureSessions() *mcpcore.SessionStore {
	m.mu.Lock()
	if m.sessions == nil {
		m.sessions = mcpcore.NewSessionStore(defaultSessionTTL, maxMCPSessions)
		m.sessions.SetOnDelete(m.ensureResSubsLocked().DeleteSession)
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
		cur.Close()
	}
	m.mu.Unlock()
	if sessionID != "" && m.sessions != nil {
		m.sessions.DetachSub(sessionID, subID)
	}
}

func (m *MCPHubV3) subscribeNotifyWithKey(sessionID string) (string, <-chan mcpcore.Notification, func(), error) {
	resSubs := m.ensureResSubs()
	subKey, isStateless := resSubs.ResolveConnKey(sessionID)
	m.mu.Lock()
	if m.subs == nil {
		m.subs = make(map[uint64]*mcpcore.NotifySub)
	}
	if len(m.subs) >= maxMCPHubNotifySubs {
		m.mu.Unlock()
		return "", nil, nil, errors.New("too many mcp event subscribers")
	}
	m.subSeq++
	id := m.subSeq
	sub := &mcpcore.NotifySub{
		SessionID: subKey,
		Ch:        make(chan mcpcore.Notification, mcpHubNotifyQueueSize),
	}
	m.subs[id] = sub
	m.mu.Unlock()

	if !isStateless {
		if !m.ensureSessions().AttachSub(subKey, id, sub) {
			m.mu.Lock()
			if cur, ok := m.subs[id]; ok {
				delete(m.subs, id)
				cur.Close()
			}
			m.mu.Unlock()
			return "", nil, nil, errors.New("mcp session not found")
		}
	}

	var once sync.Once
	return subKey, sub.Ch, func() {
		once.Do(func() {
			detachID := subKey
			if isStateless {
				detachID = ""
			}
			m.closeSubByID(detachID, id)
			if isStateless {
				resSubs.DeleteSession(subKey)
			}
		})
	}, nil
}
