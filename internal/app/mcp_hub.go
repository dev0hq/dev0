package app

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/mcpcore"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	// MCPNotifyToolsListChanged notifies MCP v3/v4 clients that the available tool catalog changed.
	MCPNotifyToolsListChanged = daemon.MCPNotifyToolsListChanged
	// MCPNotifyResourcesUpdated notifies MCP v3/v4 clients that a subscribed resource changed.
	MCPNotifyResourcesUpdated = daemon.MCPNotifyResourcesUpdated

	maxMCPAuditEntries     = maxMCPAuditRingRows
	maxMCPAuditSummaryLen  = 512
	defaultMCPWriteTimeout = 60 * time.Second
	mcpHubTokenBytes       = 32
	mcpHubListenAddr       = "127.0.0.1:0"
	mcpHubShutdownTimeout  = 5 * time.Second
)

// MCPAuditEntry records a single redacted MCP tool or hub lifecycle event.
type MCPAuditEntry struct {
	ID      string `json:"id"`
	Time    string `json:"time"`
	Tool    string `json:"tool"`
	Mode    string `json:"mode"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
}

// MCPPendingWrite describes a mutating MCP tool call awaiting user approval.
type MCPPendingWrite struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	ArgsJSON  string `json:"argsJSON"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
	IsProd    bool   `json:"isProd,omitempty"`
}

// MCPHubStatus reports the live state of the opt-in loopback MCP HTTP hub.
type MCPHubStatus struct {
	Running           bool   `json:"running"`
	URL               string `json:"url"`
	Port              int    `json:"port,omitempty"`
	Mode              string `json:"mode"`
	TokenPreview      string `json:"tokenPreview"`
	AuditCount        int    `json:"auditCount"`
	PendingCount      int    `json:"pendingCount"`
	ApproverConnected bool   `json:"approverConnected"`
	Error             string `json:"error,omitempty"`
}

type pendingMCPWriteItem struct {
	entry    MCPPendingWrite
	decision chan bool
}

type mcpHubState struct {
	mu               sync.Mutex
	running          bool
	server           *http.Server
	listener         net.Listener
	url              string
	port             int
	mode             string
	token            string // held strictly in memory; never written to disk or logs
	lastErr          string
	stopCh           chan struct{}
	writeTimeout     time.Duration
	bus              *EventBus
	audit            []MCPAuditEntry
	auditHydrated    bool
	approverOverride *bool
	pending          map[string]*pendingMCPWriteItem
	pendingOrder     []string
	sessionRules     map[string]*MCPToolSessionRule
	seq              uint64
	notifySubs       map[uint64]*mcpcore.NotifySub
	notifySeq        uint64
	sessions         *mcpcore.SessionStore
	replay           *mcpcore.SSEReplayRing
	resSubs          *mcpcore.ResourceSubTracker
	daemonEndpoint   string
}

var (
	mcpHubRegistryMu sync.Mutex
	mcpHubRegistry   = make(map[*App]*mcpHubState)
)

func (a *App) mcpHub() *mcpHubState {
	if a == nil {
		return nil
	}
	mcpHubRegistryMu.Lock()
	defer mcpHubRegistryMu.Unlock()
	if st, ok := mcpHubRegistry[a]; ok {
		return st
	}
	st := &mcpHubState{
		writeTimeout: defaultMCPWriteTimeout,
		bus:          NewEventBus(),
		pending:      make(map[string]*pendingMCPWriteItem),
	}
	mcpHubRegistry[a] = st
	return st
}

// MCPBus returns the EventBus used to publish mcp:write-pending and mcp:hub-updated events.
func (a *App) MCPBus() *EventBus {
	if a == nil {
		return nil
	}
	if a.host != nil {
		a.host.mu.RLock()
		hostBus := a.host.deps.Bus
		a.host.mu.RUnlock()
		if hostBus != nil {
			return hostBus
		}
	}
	h := a.mcpHub()
	if h == nil {
		return nil
	}
	h.mu.Lock()
	if h.bus == nil {
		h.bus = NewEventBus()
	}
	bus := h.bus
	h.mu.Unlock()
	return bus
}

func (a *App) emitMCPHubUpdated(st MCPHubStatus) {
	Publish(a.MCPBus(), "mcp:hub-updated", st)
	a.emitEvent("mcp:hub-updated", st)
}

func (a *App) existingMCPHub() *mcpHubState {
	if a == nil {
		return nil
	}
	mcpHubRegistryMu.Lock()
	defer mcpHubRegistryMu.Unlock()
	return mcpHubRegistry[a]
}

func generateMCPHubToken() (string, error) {
	buf := make([]byte, mcpHubTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate mcp bearer token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func (h *mcpHubState) nextIDLocked(prefix string) string {
	h.seq++
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, h.seq)
	}
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(rnd[:]))
}

func maskMCPToken(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 10 {
		return "••••"
	}
	return token[:4] + "…" + token[len(token)-4:]
}

func normalizeMCPHubMode(mode string) (string, error) {
	m := strings.TrimSpace(mode)
	if m == "" {
		return MCPModeReadOnly, nil
	}
	switch m {
	case MCPModeReadOnly, MCPModeInteractiveWrite:
		return m, nil
	default:
		return "", fmt.Errorf("unsupported mcp hub mode %q (expected %q or %q)", m, MCPModeReadOnly, MCPModeInteractiveWrite)
	}
}

func scrubMCPSecret(input, token string) string {
	out := store.Redact(input)
	if token != "" && strings.Contains(out, token) {
		out = strings.ReplaceAll(out, token, "[REDACTED]")
	}
	return out
}

func truncateMCPSummary(s string) string {
	if len(s) <= maxMCPAuditSummaryLen {
		return s
	}
	return s[:maxMCPAuditSummaryLen] + "…"
}

func (h *mcpHubState) recordAuditLocked(tool, mode, status, summary string) MCPAuditEntry {
	entry := MCPAuditEntry{
		ID:      h.nextIDLocked("aud"),
		Time:    time.Now().UTC().Format(time.RFC3339),
		Tool:    scrubMCPSecret(strings.TrimSpace(tool), h.token),
		Mode:    strings.TrimSpace(mode),
		Status:  strings.TrimSpace(status),
		Summary: truncateMCPSummary(scrubMCPSecret(strings.TrimSpace(summary), h.token)),
	}
	if entry.Mode == "" {
		entry.Mode = MCPModeReadOnly
	}
	h.audit = append(h.audit, entry)
	if len(h.audit) > maxMCPAuditEntries {
		overflow := len(h.audit) - maxMCPAuditEntries
		copy(h.audit, h.audit[overflow:])
		h.audit = h.audit[:maxMCPAuditEntries]
	}
	return entry
}

func (a *App) recordMCPAudit(tool, mode, status, summary string) {
	h := a.mcpHub()
	if h == nil {
		return
	}
	a.hydrateMCPAudit(h)
	h.mu.Lock()
	entry := h.recordAuditLocked(tool, mode, status, summary)
	h.mu.Unlock()
	a.persistMCPAudit(entry)
}

func (h *mcpHubState) statusLocked(approverConnected bool) MCPHubStatus {
	return MCPHubStatus{
		Running:           h.running,
		URL:               h.url,
		Port:              h.port,
		Mode:              h.mode,
		TokenPreview:      maskMCPToken(h.token),
		AuditCount:        len(h.audit),
		PendingCount:      len(h.pending),
		ApproverConnected: approverConnected,
		Error:             h.lastErr,
	}
}

func (h *mcpHubState) removePendingLocked(id string) (*pendingMCPWriteItem, bool) {
	item, ok := h.pending[id]
	if !ok {
		return nil, false
	}
	delete(h.pending, id)
	for i, pid := range h.pendingOrder {
		if pid == id {
			h.pendingOrder = append(h.pendingOrder[:i], h.pendingOrder[i+1:]...)
			break
		}
	}
	return item, true
}

func (h *mcpHubState) writeTimeoutOrDefaultLocked() time.Duration {
	if h.writeTimeout > 0 {
		return h.writeTimeout
	}
	return defaultMCPWriteTimeout
}

func (a *App) requestMCPWriteApprovalErr(tool string, args json.RawMessage) error {
	if !a.HasMCPApprover() {
		a.recordMCPAudit(tool, MCPModeInteractiveWrite, "denied", ErrMCPNoGUIApprover.Error())
		if h := a.existingMCPHub(); h != nil {
			h.mu.Lock()
			st := h.statusLocked(false)
			h.mu.Unlock()
			a.emitMCPHubUpdated(st)
		}
		return ErrMCPNoGUIApprover
	}
	if a.tryConsumeMCPSessionRule(tool, args) {
		return nil
	}
	if !a.requestMCPWriteApproval(tool, args) {
		return fmt.Errorf("mcp write confirmation denied for tool %q", tool)
	}
	return nil
}

func (a *App) requestMCPWriteApproval(tool string, args json.RawMessage) bool {
	h := a.mcpHub()
	if h == nil {
		return false
	}
	a.hydrateMCPAudit(h)
	raw := bytes.TrimSpace(args)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}

	approver := a.HasMCPApprover()
	isProd := a.isMCPArgsTargetingProd(tool, raw)
	now := time.Now().UTC()
	h.mu.Lock()
	id := h.nextIDLocked("wr")
	stopCh := h.stopCh
	timeout := h.writeTimeoutOrDefaultLocked()
	mode := h.mode
	item := &pendingMCPWriteItem{
		entry: MCPPendingWrite{
			ID:        id,
			Tool:      scrubMCPSecret(strings.TrimSpace(tool), h.token),
			ArgsJSON:  scrubMCPSecret(string(raw), h.token),
			CreatedAt: now.Format(time.RFC3339),
			ExpiresAt: now.Add(timeout).Format(time.RFC3339),
			IsProd:    isProd,
		},
		decision: make(chan bool, 1),
	}
	if h.pending == nil {
		h.pending = make(map[string]*pendingMCPWriteItem)
	}
	h.pending[id] = item
	h.pendingOrder = append(h.pendingOrder, id)
	pendingEntry := h.recordAuditLocked(item.entry.Tool, mode, "pending", "awaiting user approval")
	stAfterQueue := h.statusLocked(approver)
	h.mu.Unlock()
	a.persistMCPAudit(pendingEntry)

	Publish(a.MCPBus(), "mcp:write-pending", item.entry)
	a.emitEvent("mcp:write-pending", item.entry)
	a.emitMCPHubUpdated(stAfterQueue)
	a.Notify("mcp", "MCP write approval required", fmt.Sprintf("Tool %s requested write access (60s timeout)", item.entry.Tool))

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	if stopCh == nil {
		select {
		case approved := <-item.decision:
			return approved
		case <-timer.C:
			h.mu.Lock()
			var stTimeout MCPHubStatus
			var timeoutEntry MCPAuditEntry
			removedAny := false
			if _, removed := h.removePendingLocked(id); removed {
				removedAny = true
				timeoutEntry = h.recordAuditLocked(item.entry.Tool, h.mode, "timeout", "write approval timed out (denied)")
				stTimeout = h.statusLocked(a.hasMCPApproverLocked(h))
			}
			h.mu.Unlock()
			if removedAny {
				a.persistMCPAudit(timeoutEntry)
				a.emitMCPHubUpdated(stTimeout)
			}
			return false
		}
	}

	select {
	case approved := <-item.decision:
		return approved
	case <-stopCh:
		h.mu.Lock()
		var stopEntry MCPAuditEntry
		removedAny := false
		if _, removed := h.removePendingLocked(id); removed {
			removedAny = true
			stopEntry = h.recordAuditLocked(item.entry.Tool, h.mode, "denied", "hub stopped before approval")
		}
		h.mu.Unlock()
		if removedAny {
			a.persistMCPAudit(stopEntry)
		}
		return false
	case <-timer.C:
		h.mu.Lock()
		var stTimeout MCPHubStatus
		var timeoutEntry MCPAuditEntry
		removedAny := false
		if _, removed := h.removePendingLocked(id); removed {
			removedAny = true
			timeoutEntry = h.recordAuditLocked(item.entry.Tool, h.mode, "timeout", "write approval timed out (denied)")
			stTimeout = h.statusLocked(a.hasMCPApproverLocked(h))
		}
		h.mu.Unlock()
		if removedAny {
			a.persistMCPAudit(timeoutEntry)
			a.emitMCPHubUpdated(stTimeout)
		}
		return false
	}
}
