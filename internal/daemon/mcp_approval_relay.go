package daemon

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// MCPNotifyToolsListChanged notifies MCP v3 clients that the available tool catalog changed.
	MCPNotifyToolsListChanged = "notifications/tools/list_changed"
	// MCPNotifyResourcesUpdated notifies MCP v3 clients that a subscribed resource changed.
	MCPNotifyResourcesUpdated = "notifications/resources/updated"

	// EventMCPApprovalRequest is emitted to attached GUI clients when a mutating MCP tool needs approval.
	EventMCPApprovalRequest = "mcp.approval.request"
	// EventMCPApprovalResolved is emitted when a pending MCP approval is approved, denied, or timed out.
	EventMCPApprovalResolved = "mcp.approval.resolved"
	// EventMCPApprover is emitted when GUI approver presence changes.
	EventMCPApprover = "mcp.approver"
	// EventMCPNotification is emitted when an MCP v3 notification is broadcast.
	EventMCPNotification = "mcp.notification"

	// MCPModeReadOnly rejects all mutating MCP tool calls (default).
	MCPModeReadOnly = "read-only"
	// MCPModeInteractiveWrite permits mutating calls only via an attached GUI approver.
	MCPModeInteractiveWrite = "interactive-write"

	defaultMCPApprovalTimeout = 60 * time.Second
	maxMCPHubHTTPBodyBytes    = 1 << 20 // 1 MiB
	maxMCPHubNotifySubs       = 32
	mcpHubNotifyQueueSize     = 32
	mcpHubTokenBytes          = 32
	mcpHubShutdownTimeout     = 5 * time.Second
)

// ErrMCPNoGUIApprover is returned immediately when interactive-write is invoked in headless mode
// without a connected GUI approver (fail-closed instead of blocking until timeout).
var ErrMCPNoGUIApprover = errors.New("mcp interactive-write blocked: no GUI approver connected (headless mode fails closed)")

// MCPToolSpec describes an MCP tool exposed by a Wails-free MCPBackend.

// MCPApprovalRequest describes a pending mutating MCP tool call relayed from dev0d to an attached GUI.
type MCPApprovalRequest struct {
	ID        string `json:"id"`
	Tool      string `json:"tool"`
	ArgsJSON  string `json:"argsJSON"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
	IsProd    bool   `json:"isProd,omitempty"`
}

// MCPApprovalHandler is optionally implemented by MCPDaemonHandler to support IPC-relayed GUI approval.
type MCPApprovalHandler interface {
	ListPendingApprovals() []MCPApprovalRequest
	ResolveApproval(id string, approve bool) error
}

type pendingMCPApproval struct {
	req      MCPApprovalRequest
	decision chan bool
}

// MCPApprovalRelay coordinates fail-closed GUI approvals over dev0d IPC events/RPCs.
type MCPApprovalRelay struct {
	mu        sync.Mutex
	server    *Server
	redactFn  func(string) string
	approvers map[string]struct{}
	pending   map[string]*pendingMCPApproval
	order     []string
	seq       uint64
}

// NewMCPApprovalRelay constructs a fail-closed IPC approval relay.
func NewMCPApprovalRelay(srv *Server, redactFn func(string) string) *MCPApprovalRelay {
	return &MCPApprovalRelay{
		server:    srv,
		redactFn:  redactFn,
		approvers: make(map[string]struct{}),
		pending:   make(map[string]*pendingMCPApproval),
	}
}

func (r *MCPApprovalRelay) redact(s string) string {
	if r != nil && r.redactFn != nil {
		return r.redactFn(s)
	}
	return s
}

func (r *MCPApprovalRelay) nextIDLocked() string {
	r.seq++
	var rnd [4]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Sprintf("dappr-%d", r.seq)
	}
	return fmt.Sprintf("dappr-%s", hex.EncodeToString(rnd[:]))
}

// RegisterApprover registers a live GUI window capable of approving relayed MCP writes.
func (r *MCPApprovalRelay) RegisterApprover(windowID string) (int, error) {
	id := strings.TrimSpace(windowID)
	if id == "" || hasControlChars(id) {
		return 0, errors.New("valid windowId is required")
	}
	r.mu.Lock()
	if r.approvers == nil {
		r.approvers = make(map[string]struct{})
	}
	r.approvers[id] = struct{}{}
	n := len(r.approvers)
	r.mu.Unlock()
	return n, nil
}

// UnregisterApprover removes a GUI approver window. When count reaches 0, all pending
// approvals are immediately denied so headless MCP requests never hang.
func (r *MCPApprovalRelay) UnregisterApprover(windowID string) int {
	id := strings.TrimSpace(windowID)
	r.mu.Lock()
	delete(r.approvers, id)
	n := len(r.approvers)
	var denied []MCPApprovalRequest
	if n == 0 {
		denied = r.drainPendingLocked(false)
	}
	srv := r.server
	r.mu.Unlock()
	if srv != nil {
		for _, req := range denied {
			_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
				"id":     req.ID,
				"tool":   req.Tool,
				"status": "denied",
				"reason": ErrMCPNoGUIApprover.Error(),
			})
		}
	}
	return n
}

// HasApprover reports whether at least one GUI approver window is currently registered.
func (r *MCPApprovalRelay) HasApprover() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	ok := len(r.approvers) > 0
	r.mu.Unlock()
	return ok
}

// ApproverCount returns the number of registered GUI approver windows.
func (r *MCPApprovalRelay) ApproverCount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	n := len(r.approvers)
	r.mu.Unlock()
	return n
}

// ListPending returns a snapshot of pending relayed approvals in FIFO order.
func (r *MCPApprovalRelay) ListPending() []MCPApprovalRequest {
	if r == nil {
		return []MCPApprovalRequest{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]MCPApprovalRequest, 0, len(r.order))
	for _, id := range r.order {
		if item, ok := r.pending[id]; ok {
			out = append(out, item.req)
		}
	}
	return out
}

func (r *MCPApprovalRelay) removeLocked(id string) (*pendingMCPApproval, bool) {
	item, ok := r.pending[id]
	if !ok {
		return nil, false
	}
	delete(r.pending, id)
	for i, pid := range r.order {
		if pid == id {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	return item, true
}

func (r *MCPApprovalRelay) drainPendingLocked(approve bool) []MCPApprovalRequest {
	var out []MCPApprovalRequest
	for _, id := range append([]string(nil), r.order...) {
		if item, ok := r.removeLocked(id); ok {
			select {
			case item.decision <- approve:
			default:
			}
			out = append(out, item.req)
		}
	}
	return out
}

// DenyAll rejects all currently pending approval requests immediately.
func (r *MCPApprovalRelay) DenyAll(reason string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	denied := r.drainPendingLocked(false)
	srv := r.server
	r.mu.Unlock()
	if srv != nil {
		for _, req := range denied {
			_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
				"id":     req.ID,
				"tool":   req.Tool,
				"status": "denied",
				"reason": r.redact(reason),
			})
		}
	}
}

// Resolve approves or denies a pending relayed approval request.
// Server-side ExpiresAt is strictly enforced so a late resolve racing the timer fails closed.
func (r *MCPApprovalRelay) Resolve(id string, approve bool) error {
	cleanID := strings.TrimSpace(id)
	if cleanID == "" {
		return errors.New("approval id is required")
	}
	r.mu.Lock()
	item, ok := r.removeLocked(cleanID)
	srv := r.server
	r.mu.Unlock()
	if !ok {
		return fmt.Errorf("pending mcp approval %q not found or already resolved", cleanID)
	}
	expired := false
	if exp, err := time.Parse(time.RFC3339Nano, item.req.ExpiresAt); err == nil && time.Now().UTC().After(exp) {
		expired = true
	} else if exp, err := time.Parse(time.RFC3339, item.req.ExpiresAt); err == nil && time.Now().UTC().After(exp) {
		expired = true
	}
	if approve && expired {
		select {
		case item.decision <- false:
		default:
		}
		if srv != nil {
			_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
				"id":     item.req.ID,
				"tool":   item.req.Tool,
				"status": "timeout",
				"reason": "approval expired before resolve (denied)",
			})
		}
		return fmt.Errorf("pending mcp approval %q expired (denied)", cleanID)
	}
	select {
	case item.decision <- approve:
	default:
	}
	if srv != nil {
		status := "denied"
		if approve {
			status = "approved"
		}
		_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
			"id":     item.req.ID,
			"tool":   item.req.Tool,
			"status": status,
		})
	}
	return nil
}

// RequestApproval publishes mcp.approval.request to connected GUI windows and waits for
// mcp.approval.resolve or timeout. Strictly fails closed with ErrMCPNoGUIApprover when
// no GUI approver is attached.
func (r *MCPApprovalRelay) RequestApproval(ctx context.Context, tool string, args json.RawMessage, isProd bool, timeout time.Duration) error {
	if r == nil || !r.HasApprover() {
		return ErrMCPNoGUIApprover
	}
	if timeout <= 0 {
		timeout = defaultMCPApprovalTimeout
	}
	raw := bytes.TrimSpace(args)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	now := time.Now().UTC()

	r.mu.Lock()
	if len(r.approvers) == 0 {
		r.mu.Unlock()
		return ErrMCPNoGUIApprover
	}
	id := r.nextIDLocked()
	req := MCPApprovalRequest{
		ID:        id,
		Tool:      r.redact(strings.TrimSpace(tool)),
		ArgsJSON:  r.redact(string(raw)),
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(timeout).Format(time.RFC3339),
		IsProd:    isProd,
	}
	item := &pendingMCPApproval{
		req:      req,
		decision: make(chan bool, 1),
	}
	r.pending[id] = item
	r.order = append(r.order, id)
	srv := r.server
	r.mu.Unlock()

	if srv != nil {
		if _, err := srv.PublishStrict(EventMCPApprovalRequest, req); err != nil {
			r.mu.Lock()
			_, _ = r.removeLocked(id)
			r.mu.Unlock()
			return fmt.Errorf("%w: publish %s: %w", ErrMCPNoGUIApprover, EventMCPApprovalRequest, err)
		}
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	if ctx == nil {
		ctx = context.Background()
	}

	select {
	case approved := <-item.decision:
		if !approved {
			if !r.HasApprover() {
				return ErrMCPNoGUIApprover
			}
			return fmt.Errorf("mcp write confirmation denied for tool %q", tool)
		}
		return nil
	case <-ctx.Done():
		r.mu.Lock()
		_, removed := r.removeLocked(id)
		r.mu.Unlock()
		if removed && srv != nil {
			_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
				"id":     req.ID,
				"tool":   req.Tool,
				"status": "denied",
				"reason": "request cancelled",
			})
		}
		return fmt.Errorf("mcp write confirmation cancelled for tool %q: %w", tool, ctx.Err())
	case <-timer.C:
		r.mu.Lock()
		_, removed := r.removeLocked(id)
		r.mu.Unlock()
		if removed && srv != nil {
			_ = srv.Publish(EventMCPApprovalResolved, map[string]any{
				"id":     req.ID,
				"tool":   req.Tool,
				"status": "timeout",
				"reason": "approval timed out (denied)",
			})
		}
		return fmt.Errorf("mcp write confirmation timed out for tool %q", tool)
	}
}

// MCPHubV3Config configures the Wails-free daemon-hosted MCP Hub v3 server.
