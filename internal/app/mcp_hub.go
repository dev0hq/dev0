package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"
)

const (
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
	notifySubs       map[uint64]chan mcpNotification
	notifySeq        uint64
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

// StartMCPLoopbackServer starts the opt-in loopback Streamable HTTP MCP hub on an ephemeral
// 127.0.0.1:0 port with a freshly generated in-memory Bearer token. The full token is returned
// once for UI memory copy and is never written to disk or logs.
func (a *App) StartMCPLoopbackServer(mode string) (MCPHubStatus, string, error) {
	return a.StartMCPLoopbackServerOnPort(mode, 0)
}

// StartMCPLoopbackServerOnPort starts the opt-in loopback Streamable HTTP MCP hub strictly bound
// to 127.0.0.1:<port> (port=0 picks an ephemeral OS port) with a freshly generated in-memory Bearer token.
func (a *App) StartMCPLoopbackServerOnPort(mode string, port int) (MCPHubStatus, string, error) {
	if a == nil {
		return MCPHubStatus{}, "", errors.New("app unavailable")
	}
	if !a.IsMCPEnabled() {
		return a.GetMCPHubStatus(), "", errors.New("local MCP bridge is disabled in settings")
	}
	if port < 0 || port > 65535 {
		return a.GetMCPHubStatus(), "", fmt.Errorf("invalid loopback MCP port %d (use 0 for ephemeral or 1-65535)", port)
	}
	normalizedMode, err := normalizeMCPHubMode(mode)
	if err != nil {
		return a.GetMCPHubStatus(), "", err
	}

	h := a.mcpHub()
	a.hydrateMCPAudit(h)
	approver := a.HasMCPApprover()
	h.mu.Lock()
	if h.running {
		st := h.statusLocked(approver)
		h.mu.Unlock()
		return st, "", errors.New("mcp loopback server is already running")
	}
	h.mu.Unlock()

	token, err := generateMCPHubToken()
	if err != nil {
		return a.GetMCPHubStatus(), "", err
	}
	listenAddr := mcpHubListenAddr
	if port > 0 {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", port)
	}
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return a.GetMCPHubStatus(), "", fmt.Errorf("bind loopback mcp server on %s: %w", listenAddr, err)
	}
	boundPort := port
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		boundPort = tcpAddr.Port
	}
	url := "http://" + ln.Addr().String() + "/mcp"

	policy := MCPPolicy{Mode: normalizedMode}
	if normalizedMode == MCPModeInteractiveWrite {
		policy.ConfirmWrite = a.requestMCPWriteApproval
		policy.ConfirmWriteErr = a.requestMCPWriteApprovalErr
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", a.NewMCPLoopbackHandlerWithPolicy(token, policy))
	mux.Handle("/mcp/events", a.newMCPEventsHandler(token))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	stopCh := make(chan struct{})

	h.mu.Lock()
	if h.running {
		st := h.statusLocked(approver)
		h.mu.Unlock()
		_ = ln.Close()
		return st, "", errors.New("mcp loopback server is already running")
	}
	h.running = true
	h.server = srv
	h.listener = ln
	h.url = url
	h.port = boundPort
	h.mode = normalizedMode
	h.token = token
	h.lastErr = ""
	h.stopCh = stopCh
	startEntry := h.recordAuditLocked("mcp_hub", normalizedMode, "started", "listening at "+url)
	status := h.statusLocked(approver)
	h.mu.Unlock()
	a.persistMCPAudit(startEntry)

	a.emitMCPHubUpdated(status)
	if a.logBuf != nil {
		a.log("mcp", "info", fmt.Sprintf("started loopback MCP hub at %s (%s)", url, normalizedMode))
	}

	go func() {
		serveErr := srv.Serve(ln)
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			redacted := store.Redact(serveErr.Error())
			h.mu.Lock()
			var stErr MCPHubStatus
			var errEntry MCPAuditEntry
			changed := false
			if h.server == srv {
				changed = true
				h.running = false
				h.server = nil
				h.listener = nil
				h.url = ""
				h.port = 0
				h.token = ""
				h.lastErr = redacted
				if h.stopCh != nil {
					close(h.stopCh)
					h.stopCh = nil
				}
				errEntry = h.recordAuditLocked("mcp_hub", h.mode, "error", redacted)
				stErr = h.statusLocked(a.hasMCPApproverLocked(h))
			}
			h.mu.Unlock()
			if changed {
				a.persistMCPAudit(errEntry)
				a.emitMCPHubUpdated(stErr)
			}
			if a.logBuf != nil {
				a.log("mcp", "err", "loopback MCP hub exited: "+redacted)
			}
		}
	}()

	return status, token, nil
}

// StopMCPLoopbackServer gracefully shuts down the loopback MCP hub, wipes the in-memory token,
// and denies all pending write approvals.
func (a *App) StopMCPLoopbackServer() error {
	h := a.existingMCPHub()
	if h == nil {
		return nil
	}

	h.mu.Lock()
	srv := h.server
	stopCh := h.stopCh
	mode := h.mode
	wasRunning := h.running
	h.running = false
	h.server = nil
	h.listener = nil
	h.url = ""
	h.port = 0
	h.mode = ""
	h.token = ""
	h.stopCh = nil
	h.sessionRules = nil
	for id, ch := range h.notifySubs {
		close(ch)
		delete(h.notifySubs, id)
	}
	var stopEntries []MCPAuditEntry
	for _, id := range append([]string(nil), h.pendingOrder...) {
		if item, removed := h.removePendingLocked(id); removed {
			select {
			case item.decision <- false:
			default:
			}
			stopEntries = append(stopEntries, h.recordAuditLocked(item.entry.Tool, mode, "denied", "hub stopped before approval"))
		}
	}
	if stopCh != nil {
		close(stopCh)
	}
	if wasRunning {
		stopEntries = append(stopEntries, h.recordAuditLocked("mcp_hub", mode, "stopped", "loopback MCP hub stopped"))
	}
	stAfterStop := h.statusLocked(a.hasMCPApproverLocked(h))
	h.mu.Unlock()
	for _, entry := range stopEntries {
		a.persistMCPAudit(entry)
	}

	if wasRunning {
		a.emitMCPHubUpdated(stAfterStop)
	}

	if srv == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), mcpHubShutdownTimeout)
	defer cancel()
	err := srv.Shutdown(ctx)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = srv.Close()
		return fmt.Errorf("shutdown mcp loopback server: %w", err)
	}
	if a.logBuf != nil {
		a.log("mcp", "info", "stopped loopback MCP hub")
	}
	return nil
}

// GetMCPHubStatus returns a snapshot of the loopback MCP hub state without exposing the token.
func (a *App) GetMCPHubStatus() MCPHubStatus {
	h := a.mcpHub()
	if h == nil {
		return MCPHubStatus{Mode: MCPModeReadOnly}
	}
	a.hydrateMCPAudit(h)
	approver := a.HasMCPApprover()
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.statusLocked(approver)
	if st.Mode == "" {
		st.Mode = MCPModeReadOnly
	}
	return st
}

// ListMCPAuditLog returns up to the last 1,000 persisted redacted MCP audit entries, newest first.
func (a *App) ListMCPAuditLog() []MCPAuditEntry {
	h := a.mcpHub()
	if h == nil {
		return []MCPAuditEntry{}
	}
	a.hydrateMCPAudit(h)
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]MCPAuditEntry, len(h.audit))
	for i := range h.audit {
		out[i] = h.audit[len(h.audit)-1-i]
	}
	return out
}

// ListPendingMCPWrites returns all currently pending mutating MCP tool calls awaiting approval.
func (a *App) ListPendingMCPWrites() []MCPPendingWrite {
	h := a.existingMCPHub()
	if h == nil {
		return []MCPPendingWrite{}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]MCPPendingWrite, 0, len(h.pendingOrder))
	for _, id := range h.pendingOrder {
		if item, ok := h.pending[id]; ok {
			out = append(out, item.entry)
		}
	}
	return out
}

// ResolveMCPWrite approves or denies a pending mutating MCP tool call.
func (a *App) ResolveMCPWrite(id string, approve bool) error {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return errors.New("pending write id is required")
	}
	h := a.existingMCPHub()
	if h == nil {
		return fmt.Errorf("pending mcp write %q not found", trimmed)
	}
	h.mu.Lock()
	item, ok := h.removePendingLocked(trimmed)
	if !ok {
		h.mu.Unlock()
		return fmt.Errorf("pending mcp write %q not found or already resolved", trimmed)
	}
	status := "denied"
	summary := "rejected by user"
	if approve {
		status = "approved"
		summary = "approved by user"
	}
	resolveEntry := h.recordAuditLocked(item.entry.Tool, h.mode, status, summary)
	stAfterResolve := h.statusLocked(a.hasMCPApproverLocked(h))
	h.mu.Unlock()
	a.persistMCPAudit(resolveEntry)

	select {
	case item.decision <- approve:
	default:
	}
	a.emitMCPHubUpdated(stAfterResolve)
	return nil
}

// StartMCPLoopbackServer starts the opt-in loopback MCP HTTP hub (exposed on ShellAPI).
func (s *ShellAPI) StartMCPLoopbackServer(mode string) (MCPHubStatus, string, error) {
	return s.a.StartMCPLoopbackServer(mode)
}

// StartMCPLoopbackServerOnPort starts the opt-in loopback MCP HTTP hub on 127.0.0.1:<port> (exposed on ShellAPI).
func (s *ShellAPI) StartMCPLoopbackServerOnPort(mode string, port int) (MCPHubStatus, string, error) {
	return s.a.StartMCPLoopbackServerOnPort(mode, port)
}

// StopMCPLoopbackServer stops the opt-in loopback MCP HTTP hub (exposed on ShellAPI).
func (s *ShellAPI) StopMCPLoopbackServer() error {
	return s.a.StopMCPLoopbackServer()
}

// GetMCPHubStatus returns the live MCP hub status without exposing the Bearer token.
func (s *ShellAPI) GetMCPHubStatus() MCPHubStatus {
	return s.a.GetMCPHubStatus()
}

// ListMCPAuditLog returns the bounded, redacted MCP audit ring buffer.
func (s *ShellAPI) ListMCPAuditLog() []MCPAuditEntry {
	return s.a.ListMCPAuditLog()
}

// ListPendingMCPWrites returns pending mutating MCP write calls awaiting approval.
func (s *ShellAPI) ListPendingMCPWrites() []MCPPendingWrite {
	return s.a.ListPendingMCPWrites()
}

// ResolveMCPWrite resolves a pending MCP write call as approved or rejected.
func (s *ShellAPI) ResolveMCPWrite(id string, approve bool) error {
	return s.a.ResolveMCPWrite(id, approve)
}

// NotifyMCPToolsListChanged broadcasts `notifications/tools/list_changed` to MCP v3 subscribers and the event bus.
func (a *App) NotifyMCPToolsListChanged() int {
	return a.broadcastMCPNotification(MCPNotifyToolsListChanged, nil)
}

// NotifyMCPResourcesUpdated broadcasts `notifications/resources/updated` for uri to MCP v3 subscribers and the event bus.
func (a *App) NotifyMCPResourcesUpdated(uri string) int {
	cleanURI := strings.TrimSpace(uri)
	if cleanURI == "" {
		return 0
	}
	raw, err := json.Marshal(map[string]string{"uri": store.Redact(cleanURI)})
	if err != nil {
		return 0
	}
	return a.broadcastMCPNotification(MCPNotifyResourcesUpdated, raw)
}

func (a *App) broadcastMCPNotification(method string, params json.RawMessage) int {
	if a == nil {
		return 0
	}
	note := mcpNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	delivered := 0
	if h := a.existingMCPHub(); h != nil {
		h.mu.Lock()
		for _, ch := range h.notifySubs {
			select {
			case ch <- note:
				delivered++
			default:
			}
		}
		h.mu.Unlock()
	}
	Publish(a.MCPBus(), "mcp:notification", note)
	a.emitEvent("mcp:notification", note)
	return delivered
}
