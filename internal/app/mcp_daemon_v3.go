package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/store"
)

const (
	// MCPNotifyToolsListChanged notifies MCP v3 clients that the available tool catalog changed.
	MCPNotifyToolsListChanged = "notifications/tools/list_changed"
	// MCPNotifyResourcesUpdated notifies MCP v3 clients that a subscribed resource changed.
	MCPNotifyResourcesUpdated = "notifications/resources/updated"

	maxMCPDaemonNotifySubs   = 32
	mcpDaemonNotifyQueueSize = 32
)

// MCPDaemonV3Config configures the optional daemon-hosted loopback MCP Hub v3 controller.
type MCPDaemonV3Config struct {
	Owned      bool
	Mode       string
	Port       int
	App        *App
	IPCServer  *daemon.Server
	AuditLogFn func(entry MCPAuditEntry)
}

// MCPDaemonV3 hosts an optional loopback-only Streamable HTTP + SSE MCP v3 server inside dev0d.
// Mutating tool calls strictly fail closed with ErrMCPNoGUIApprover whenever no GUI approver is attached.
type MCPDaemonV3 struct {
	mu        sync.Mutex
	owned     bool
	running   bool
	mode      string
	port      int
	url       string
	token     string // strictly in-memory; never persisted or logged
	lastErr   string
	server    *http.Server
	listener  net.Listener
	app       *App
	ipcServer *daemon.Server
	relay     *daemon.MCPApprovalRelay
	auditFn   func(entry MCPAuditEntry)
	subs      map[uint64]chan mcpNotification
	subSeq    uint64
}

// NewMCPDaemonV3 constructs a daemon-hosted MCP Hub v3 controller implementing daemon.MCPDaemonHandler
// and daemon.MCPApprovalHandler.
func NewMCPDaemonV3(cfg MCPDaemonV3Config) *MCPDaemonV3 {
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = MCPModeReadOnly
	}
	return &MCPDaemonV3{
		owned:     cfg.Owned,
		mode:      mode,
		port:      cfg.Port,
		app:       cfg.App,
		ipcServer: cfg.IPCServer,
		relay:     daemon.NewMCPApprovalRelay(cfg.IPCServer, store.Redact),
		auditFn:   cfg.AuditLogFn,
		subs:      make(map[uint64]chan mcpNotification),
	}
}

// Status returns a secret-free snapshot of the daemon-hosted MCP Hub v3 state.
func (m *MCPDaemonV3) Status() daemon.MCPDaemonStatus {
	if m == nil {
		return daemon.MCPDaemonStatus{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	count := m.relay.ApproverCount()
	return daemon.MCPDaemonStatus{
		Owned:             m.owned,
		Running:           m.running,
		URL:               m.url,
		Mode:              m.mode,
		ApproverConnected: count > 0,
		ApproverCount:     count,
		Error:             m.lastErr,
	}
}

// SetOwned toggles daemon MCP ownership live without restarting dev0d.
// Turning ownership off while running stops the server and denies pending approvals.
func (m *MCPDaemonV3) SetOwned(own bool) {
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

// StatusV4 returns MCPHubV4Status including Streamable HTTP 2025-03-26 session count.
func (m *MCPDaemonV3) StatusV4() daemon.MCPHubV4Status {
	st := m.Status()
	sessions := 0
	if m != nil && m.app != nil {
		if h := m.app.existingMCPHub(); h != nil && h.sessions != nil {
			sessions = h.sessions.count()
		}
	}
	return daemon.MCPHubV4Status{
		MCPDaemonStatus: st,
		ProtocolVersion: MCPProtocolVersionV4,
		ActiveSessions:  sessions,
	}
}

// RegisterApprover registers a live GUI window capable of approving interactive-write calls.
func (m *MCPDaemonV3) RegisterApprover(windowID string) (int, error) {
	if m == nil || m.relay == nil {
		return 0, errors.New("mcp approval relay unavailable")
	}
	return m.relay.RegisterApprover(windowID)
}

// UnregisterApprover removes a GUI approver window. When the count hits 0, interactive-write fails closed
// and any pending relayed approvals are denied immediately.
func (m *MCPDaemonV3) UnregisterApprover(windowID string) int {
	if m == nil || m.relay == nil {
		return 0
	}
	return m.relay.UnregisterApprover(windowID)
}

// HasApprover reports whether at least one GUI approver window is currently attached.
func (m *MCPDaemonV3) HasApprover() bool {
	return m != nil && m.relay != nil && m.relay.HasApprover()
}

// ListPendingApprovals returns currently pending IPC-relayed MCP approval requests.
func (m *MCPDaemonV3) ListPendingApprovals() []daemon.MCPApprovalRequest {
	if m == nil || m.relay == nil {
		return []daemon.MCPApprovalRequest{}
	}
	return m.relay.ListPending()
}

// ResolveApproval approves or denies a pending IPC-relayed MCP approval request.
func (m *MCPDaemonV3) ResolveApproval(id string, approve bool) error {
	if m == nil || m.relay == nil {
		return errors.New("mcp approval relay unavailable")
	}
	return m.relay.Resolve(id, approve)
}

// RequireGUIApprover enforces the fail-closed headless guard for daemon-hosted MCP interactive-write calls.
func (m *MCPDaemonV3) RequireGUIApprover(tool string) error {
	if m.HasApprover() {
		return nil
	}
	if m != nil && m.auditFn != nil {
		m.auditFn(MCPAuditEntry{
			Time:    time.Now().UTC().Format(time.RFC3339),
			Tool:    store.Redact(strings.TrimSpace(tool)),
			Mode:    MCPModeInteractiveWrite,
			Status:  "denied",
			Summary: ErrMCPNoGUIApprover.Error(),
		})
	}
	return ErrMCPNoGUIApprover
}

// Notify broadcasts an MCP v3 JSON-RPC notification (`notifications/tools/list_changed` or
// `notifications/resources/updated`) to all connected SSE clients and returns the delivered count.
func (m *MCPDaemonV3) Notify(method string, params json.RawMessage) (int, error) {
	if m == nil {
		return 0, errors.New("mcp daemon controller unavailable")
	}
	clean := strings.TrimSpace(method)
	if clean != MCPNotifyToolsListChanged && clean != MCPNotifyResourcesUpdated {
		return 0, fmt.Errorf("unsupported mcp notification method %q", method)
	}
	if len(params) > 0 && !json.Valid(params) {
		return 0, errors.New("invalid mcp notification params json")
	}
	if clean == MCPNotifyResourcesUpdated && len(params) > 0 {
		redacted := store.Redact(string(params))
		if json.Valid([]byte(redacted)) {
			params = json.RawMessage(redacted)
		}
	}
	note := mcpNotification{
		JSONRPC: "2.0",
		Method:  clean,
		Params:  params,
	}
	delivered := 0
	m.mu.Lock()
	for _, ch := range m.subs {
		select {
		case ch <- note:
			delivered++
		default:
		}
	}
	app := m.app
	m.mu.Unlock()
	if app != nil {
		if h := app.existingMCPHub(); h != nil {
			h.mu.Lock()
			for _, sub := range h.notifySubs {
				if sub.send(note) {
					delivered++
				}
			}
			h.mu.Unlock()
		}
	}
	return delivered, nil
}

// BuildPolicy constructs a fail-closed MCPPolicy for daemon-hosted MCP Hub v3 requests.
// Even when interactive-write is requested, mutating calls return ErrMCPNoGUIApprover if no GUI is attached.
func (m *MCPDaemonV3) BuildPolicy() MCPPolicy {
	m.mu.Lock()
	mode := m.mode
	app := m.app
	m.mu.Unlock()
	if mode != MCPModeInteractiveWrite {
		return DefaultMCPPolicy()
	}
	return MCPPolicy{
		Mode: MCPModeInteractiveWrite,
		ConfirmWriteErr: func(tool string, args json.RawMessage) error {
			if err := m.RequireGUIApprover(tool); err != nil {
				return err
			}
			if m.ipcServer != nil && m.relay != nil {
				isProd := app != nil && app.isMCPArgsTargetingProd(tool, args)
				return m.relay.RequestApproval(context.Background(), tool, args, isProd, defaultMCPWriteTimeout)
			}
			if app == nil {
				return ErrMCPNoGUIApprover
			}
			return app.requestMCPWriteApprovalErr(tool, args)
		},
	}
}

// Start launches the loopback-only MCP Hub v3 HTTP + SSE server and returns status and one-time Bearer token.
func (m *MCPDaemonV3) Start(mode string, port int) (daemon.MCPDaemonStatus, string, error) {
	if m == nil {
		return daemon.MCPDaemonStatus{}, "", errors.New("mcp daemon controller unavailable")
	}
	normMode, err := normalizeMCPHubMode(mode)
	if err != nil {
		return m.Status(), "", err
	}
	if port < 0 || port > 65535 {
		return m.Status(), "", fmt.Errorf("invalid loopback MCP port %d", port)
	}
	m.mu.Lock()
	if !m.owned {
		st := daemon.MCPDaemonStatus{Owned: false, Mode: normMode}
		m.mu.Unlock()
		return st, "", errors.New("daemon MCP ownership is disabled (set daemon.ownMCP=true)")
	}
	if m.running {
		m.mu.Unlock()
		return m.Status(), "", errors.New("daemon mcp hub v3 is already running")
	}
	m.mu.Unlock()

	token, err := generateMCPHubToken()
	if err != nil {
		return m.Status(), "", err
	}
	listenAddr := mcpHubListenAddr
	if port > 0 {
		listenAddr = fmt.Sprintf("127.0.0.1:%d", port)
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(context.Background(), "tcp", listenAddr)
	if err != nil {
		return m.Status(), "", fmt.Errorf("bind daemon mcp v3 on %s: %w", listenAddr, err)
	}
	boundPort := port
	if tcpAddr, ok := ln.Addr().(*net.TCPAddr); ok {
		boundPort = tcpAddr.Port
	}
	url := "http://" + ln.Addr().String() + "/mcp"

	mux := http.NewServeMux()
	mux.Handle("/mcp", m.rpcHandler(token))
	mux.Handle("/mcp/events", m.eventsHandler(token))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      0, // SSE stream lives until client disconnect or shutdown
		IdleTimeout:       60 * time.Second,
	}

	m.mu.Lock()
	m.running = true
	m.mode = normMode
	m.port = boundPort
	m.url = url
	m.token = token
	m.lastErr = ""
	m.server = srv
	m.listener = ln
	m.mu.Unlock()

	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			m.mu.Lock()
			if m.server == srv {
				m.running = false
				m.server = nil
				m.listener = nil
				m.url = ""
				m.port = 0
				m.token = ""
				m.lastErr = store.Redact(serveErr.Error())
			}
			m.mu.Unlock()
		}
	}()

	return m.Status(), token, nil
}

// Stop gracefully shuts down the daemon-hosted MCP Hub v3 server, wipes the token, and closes SSE streams.
func (m *MCPDaemonV3) Stop() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	srv := m.server
	m.running = false
	m.server = nil
	m.listener = nil
	m.url = ""
	m.port = 0
	m.token = ""
	for id, ch := range m.subs {
		close(ch)
		delete(m.subs, id)
	}
	app := m.app
	m.mu.Unlock()
	if app != nil {
		if h := app.existingMCPHub(); h != nil {
			h.mu.Lock()
			for id, sub := range h.notifySubs {
				delete(h.notifySubs, id)
				sub.close()
			}
			sessions := h.sessions
			h.sessions = nil
			h.mu.Unlock()
			if sessions != nil {
				sessions.clear()
			}
		}
	}
	if m.relay != nil {
		m.relay.DenyAll("daemon mcp hub stopped")
	}
	if srv == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpHubShutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = srv.Close()
		return err
	}
	return nil
}

func (m *MCPDaemonV3) rpcHandler(token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if m.app == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if !isLoopbackRemoteAddr(r.RemoteAddr) {
				http.Error(w, "forbidden: loopback only", http.StatusForbidden)
				return
			}
			if err := validateMCPLoopbackHostOrigin(r); err != nil {
				http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
				return
			}
			presented, ok := bearerToken(r.Header.Get("Authorization"))
			if !ok || subtle.ConstantTimeCompare([]byte(presented), []byte(token)) != 1 {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			http.Error(w, "mcp app backend unavailable", http.StatusServiceUnavailable)
			return
		}
		m.app.NewMCPLoopbackHandlerWithPolicy(token, m.BuildPolicy()).ServeHTTP(w, r)
	})
}

func (m *MCPDaemonV3) eventsHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !isLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := validateMCPLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		presented, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		ch, cancel, err := m.subscribeNotify()
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		defer cancel()

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Connection", "keep-alive")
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
	})
}

func (m *MCPDaemonV3) subscribeNotify() (<-chan mcpNotification, func(), error) {
	m.mu.Lock()
	if len(m.subs) >= maxMCPDaemonNotifySubs {
		m.mu.Unlock()
		return nil, nil, errors.New("too many mcp event subscribers")
	}
	m.subSeq++
	id := m.subSeq
	ch := make(chan mcpNotification, mcpDaemonNotifyQueueSize)
	m.subs[id] = ch
	m.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			m.mu.Lock()
			if cur, ok := m.subs[id]; ok {
				delete(m.subs, id)
				close(cur)
			}
			m.mu.Unlock()
		})
	}, nil
}
