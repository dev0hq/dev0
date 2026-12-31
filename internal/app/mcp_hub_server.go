package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/mcpcore"
	"github.com/dev0hq/dev0/internal/store"
)

func (a *App) useDaemonMCP() bool {
	return a != nil && !a.inProcess && DaemonOwnMCP(a.getConfig().Daemon)
}

func (a *App) daemonMCPEndpoint() (string, error) {
	if h := a.existingMCPHub(); h != nil {
		h.mu.Lock()
		ep := strings.TrimSpace(h.daemonEndpoint)
		h.mu.Unlock()
		if ep != "" {
			return ep, nil
		}
	}
	return daemon.DefaultEndpoint()
}

func daemonMCPStatusToHub(st daemon.MCPDaemonStatus, pendingCount, auditCount int) MCPHubStatus {
	mode := strings.TrimSpace(st.Mode)
	if mode == "" {
		mode = MCPModeReadOnly
	}
	return MCPHubStatus{
		Running:           st.Running,
		URL:               st.URL,
		Mode:              mode,
		AuditCount:        auditCount,
		PendingCount:      pendingCount,
		ApproverConnected: st.ApproverConnected,
		Error:             st.Error,
	}
}

func (a *App) fetchDaemonMCPAudit(limit, offset int) ([]MCPAuditEntry, int, bool) {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return nil, 0, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	var resp struct {
		Entries []MCPAuditEntry `json:"entries"`
		Total   int             `json:"total"`
	}
	if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.audit.list", map[string]any{
		"limit":  limit,
		"offset": offset,
	}, &resp); err != nil {
		return nil, 0, false
	}
	if resp.Entries == nil {
		resp.Entries = []MCPAuditEntry{}
	}
	return resp.Entries, resp.Total, true
}

func (a *App) localMCPAuditCount() int {
	h := a.existingMCPHub()
	if h == nil {
		return 0
	}
	a.hydrateMCPAudit(h)
	h.mu.Lock()
	n := len(h.audit)
	h.mu.Unlock()
	return n
}

func (a *App) getDaemonMCPHubStatus() MCPHubStatus {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return MCPHubStatus{Mode: MCPModeReadOnly, Error: store.Redact(err.Error())}
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	client := daemon.NewClient(ep, daemon.DefaultDialTimeout)
	var v4 daemon.MCPHubV4Status
	if err := client.Call(ctx, "mcp.hub.v4.status", nil, &v4); err != nil {
		var v3 daemon.MCPDaemonStatus
		if err2 := client.Call(ctx, "mcp.status", nil, &v3); err2 != nil {
			return MCPHubStatus{Mode: MCPModeReadOnly, Error: store.Redact(err.Error())}
		}
		v4.MCPDaemonStatus = v3
	}
	var pending []daemon.MCPApprovalRequest
	_ = client.Call(ctx, "mcp.approval.pending", nil, &pending)
	auditCount := 0
	if _, total, ok := a.fetchDaemonMCPAudit(1, 0); ok {
		auditCount = total
	} else {
		auditCount = a.localMCPAuditCount()
	}
	return daemonMCPStatusToHub(v4.MCPDaemonStatus, len(pending), auditCount)
}

func (a *App) startDaemonMCPHub(mode string, port int) (MCPHubStatus, string, error) {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return MCPHubStatus{Mode: mode, Error: store.Redact(err.Error())}, "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
	defer cancel()
	var ack struct {
		Status daemon.MCPDaemonStatus `json:"status"`
		Token  string                 `json:"token"`
	}
	if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.hub.start", map[string]any{
		"mode": mode,
		"port": port,
	}, &ack); err != nil {
		return a.getDaemonMCPHubStatus(), "", err
	}
	auditCount := 0
	if _, total, ok := a.fetchDaemonMCPAudit(1, 0); ok {
		auditCount = total
	}
	st := daemonMCPStatusToHub(ack.Status, 0, auditCount)
	a.emitMCPHubUpdated(st)
	return st, ack.Token, nil
}

func (a *App) stopDaemonMCPHub() error {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
	defer cancel()
	var st daemon.MCPDaemonStatus
	if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.hub.stop", nil, &st); err != nil {
		return err
	}
	auditCount := 0
	if _, total, ok := a.fetchDaemonMCPAudit(1, 0); ok {
		auditCount = total
	}
	a.emitMCPHubUpdated(daemonMCPStatusToHub(st, 0, auditCount))
	return nil
}

func (a *App) listDaemonPendingMCPWrites() []MCPPendingWrite {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return []MCPPendingWrite{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	var reqs []daemon.MCPApprovalRequest
	if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.approval.pending", nil, &reqs); err != nil {
		return []MCPPendingWrite{}
	}
	out := make([]MCPPendingWrite, len(reqs))
	for i, r := range reqs {
		out[i] = MCPPendingWrite{
			ID:        r.ID,
			Tool:      r.Tool,
			ArgsJSON:  r.ArgsJSON,
			CreatedAt: r.CreatedAt,
			ExpiresAt: r.ExpiresAt,
			IsProd:    r.IsProd,
		}
	}
	return out
}

func (a *App) resolveDaemonMCPWrite(id string, approve bool) error {
	ep, err := a.daemonMCPEndpoint()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
	defer cancel()
	if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.approval.resolve", map[string]any{
		"id":      id,
		"approve": approve,
	}, nil); err != nil {
		return err
	}
	a.emitMCPHubUpdated(a.getDaemonMCPHubStatus())
	return nil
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
	if a.useDaemonMCP() {
		return a.startDaemonMCPHub(normalizedMode, port)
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
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", listenAddr)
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
	if a.useDaemonMCP() {
		return a.stopDaemonMCPHub()
	}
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
	for id, sub := range h.notifySubs {
		delete(h.notifySubs, id)
		sub.Close()
	}
	sessions := h.sessions
	h.sessions = nil
	replay := h.replay
	resSubs := h.resSubs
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
	if sessions != nil {
		sessions.Clear()
	}
	if replay != nil {
		replay.Clear()
	}
	if resSubs != nil {
		resSubs.Clear()
	}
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
	if a.useDaemonMCP() {
		return a.getDaemonMCPHubStatus()
	}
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
	if a.useDaemonMCP() {
		if entries, _, ok := a.fetchDaemonMCPAudit(maxMCPAuditRingRows, 0); ok {
			return entries
		}
	}
	h := a.mcpHub()
	if h == nil {
		return []MCPAuditEntry{}
	}
	if a.db != nil && a.db.SQL() != nil {
		if entries, err := loadMCPAuditEntriesSQL(a.db, maxMCPAuditEntries); err == nil {
			out := make([]MCPAuditEntry, len(entries))
			for i := range entries {
				out[i] = entries[len(entries)-1-i]
			}
			return out
		}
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
	if a.useDaemonMCP() {
		return a.listDaemonPendingMCPWrites()
	}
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
	if a.useDaemonMCP() {
		return a.resolveDaemonMCPWrite(trimmed, approve)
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
		if raw, err := json.Marshal(note); err == nil {
			ev := h.ensureReplay().Append("message", raw)
			note.Seq = ev.Seq
			note.EventID = ev.ID
			note.Raw = ev.Data
		}
		uri := ""
		if method == MCPNotifyResourcesUpdated && len(note.Raw) > 0 {
			uri = mcpcore.ExtractNotificationURI(note.Raw)
		}
		resSubs := h.ensureResSubs()
		h.mu.Lock()
		for _, sub := range h.notifySubs {
			if method == MCPNotifyResourcesUpdated && !resSubs.ShouldDeliver(sub.SessionID, uri) {
				continue
			}
			if sub.Send(note) {
				delivered++
			}
		}
		h.mu.Unlock()
	}
	if a.useDaemonMCP() {
		if ep, err := a.daemonMCPEndpoint(); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
			payload := map[string]any{"method": method}
			if len(params) > 0 {
				payload["params"] = params
			}
			var ack struct {
				Delivered int `json:"delivered"`
			}
			if err := daemon.NewClient(ep, daemon.DefaultDialTimeout).Call(ctx, "mcp.notify", payload, &ack); err == nil {
				delivered += ack.Delivered
			}
			cancel()
		}
	}
	Publish(a.MCPBus(), "mcp:notification", note)
	a.emitEvent("mcp:notification", note)
	return delivered
}
