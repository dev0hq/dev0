package daemon

import (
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

	"github.com/dev0hq/dev0/internal/mcpcore"
)

// MCPToolSpec describes an MCP tool exposed by a Wails-free MCPBackend.
type MCPToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Mutating    bool           `json:"-"`
}

// MCPResourceSpec describes an MCP resource exposed by a Wails-free MCPBackend.
type MCPResourceSpec struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

// MCPPromptArg describes a prompt argument.
type MCPPromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

// MCPPromptSpec describes an MCP prompt exposed by a Wails-free MCPBackend.
type MCPPromptSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Arguments   []MCPPromptArg `json:"arguments,omitempty"`
}

// MCPBackend is a Wails-free interface allowing dev0d to host MCP Hub v3 directly.
type MCPBackend interface {
	Version() string
	ListTools() []MCPToolSpec
	CallTool(ctx context.Context, name string, args map[string]any) (any, error)
	ListResources() []MCPResourceSpec
	ReadResource(ctx context.Context, uri string) (any, error)
	ListPrompts() []MCPPromptSpec
	GetPrompt(name string, args map[string]string) (map[string]any, error)
	IsProdCall(tool string, rawArgs json.RawMessage) bool
	Audit(tool, mode, status, summary string)
}

// MCPHubV3Config configures the Wails-free daemon-hosted MCP Hub v3 server.
type MCPHubV3Config struct {
	Owned           bool
	Mode            string
	Port            int
	Backend         MCPBackend
	IPCServer       *Server
	Redact          func(string) string
	ApprovalTimeout time.Duration
}

type mcpHubNotification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	seq     uint64
	eventID string
	raw     []byte
}

// MCPHubV3 is a Wails-free loopback-only Streamable HTTP + SSE MCP v3 server for dev0d.
type MCPHubV3 struct {
	mu       sync.Mutex
	owned    bool
	running  bool
	mode     string
	port     int
	url      string
	token    string
	lastErr  string
	server   *http.Server
	listener net.Listener
	backend  MCPBackend
	relay    *MCPApprovalRelay
	redactFn func(string) string
	timeout  time.Duration
	subs     map[uint64]*mcpSessionSub
	subSeq   uint64
	sessions *mcpSessionStore
	replay   *mcpcore.SSEReplayRing
	resSubs  *mcpcore.ResourceSubTracker
}

// NewMCPHubV3 constructs a Wails-free daemon-hosted MCP Hub v3/v4 controller.
func NewMCPHubV3(cfg MCPHubV3Config) *MCPHubV3 {
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = MCPModeReadOnly
	}
	timeout := cfg.ApprovalTimeout
	if timeout <= 0 {
		timeout = defaultMCPApprovalTimeout
	}
	resSubs := mcpcore.NewResourceSubTracker()
	sessions := newMCPSessionStore(defaultSessionTTL)
	sessions.setOnDelete(resSubs.DeleteSession)
	return &MCPHubV3{
		owned:    cfg.Owned,
		mode:     mode,
		port:     cfg.Port,
		backend:  cfg.Backend,
		relay:    NewMCPApprovalRelay(cfg.IPCServer, cfg.Redact),
		redactFn: cfg.Redact,
		timeout:  timeout,
		subs:     make(map[uint64]*mcpSessionSub),
		sessions: sessions,
		replay:   mcpcore.NewSSEReplayRing(mcpcore.DefaultReplayRingSize),
		resSubs:  resSubs,
	}
}

func (m *MCPHubV3) redact(s string) string {
	if m != nil && m.redactFn != nil {
		return m.redactFn(s)
	}
	return s
}

func (m *MCPHubV3) scrub(s, token string) string {
	out := m.redact(s)
	if token != "" && strings.Contains(out, token) {
		out = strings.ReplaceAll(out, token, "[REDACTED]")
	}
	return out
}

// Status returns a secret-free snapshot of the MCP Hub v3 state.
func (m *MCPHubV3) Status() MCPDaemonStatus {
	if m == nil {
		return MCPDaemonStatus{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	count := m.relay.ApproverCount()
	return MCPDaemonStatus{
		Owned:             m.owned,
		Running:           m.running,
		URL:               m.url,
		Mode:              m.mode,
		ApproverConnected: count > 0,
		ApproverCount:     count,
		Error:             m.lastErr,
	}
}

// Token returns the active in-memory Bearer token while the hub is running,
// or an empty string when stopped. Never log or persist the returned value.
func (m *MCPHubV3) Token() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running {
		return ""
	}
	return m.token
}

// RegisterApprover registers a GUI approver window.
func (m *MCPHubV3) RegisterApprover(windowID string) (int, error) {
	if m == nil || m.relay == nil {
		return 0, errors.New("mcp approval relay unavailable")
	}
	return m.relay.RegisterApprover(windowID)
}

// UnregisterApprover removes a GUI approver window; drops pending calls when count reaches 0.
func (m *MCPHubV3) UnregisterApprover(windowID string) int {
	if m == nil || m.relay == nil {
		return 0
	}
	return m.relay.UnregisterApprover(windowID)
}

// HasApprover reports whether at least one GUI approver is attached.
func (m *MCPHubV3) HasApprover() bool {
	return m != nil && m.relay != nil && m.relay.HasApprover()
}

// ListPendingApprovals returns currently pending relayed approval requests.
func (m *MCPHubV3) ListPendingApprovals() []MCPApprovalRequest {
	if m == nil || m.relay == nil {
		return []MCPApprovalRequest{}
	}
	return m.relay.ListPending()
}

// ResolveApproval approves or denies a pending relayed approval request.
func (m *MCPHubV3) ResolveApproval(id string, approve bool) error {
	if m == nil || m.relay == nil {
		return errors.New("mcp approval relay unavailable")
	}
	return m.relay.Resolve(id, approve)
}

// Notify broadcasts an MCP v3/v4 JSON-RPC notification to all connected SSE subscribers.
func (m *MCPHubV3) Notify(method string, params json.RawMessage) (int, error) {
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
		redacted := m.redact(string(params))
		if json.Valid([]byte(redacted)) {
			params = json.RawMessage(redacted)
		}
	}
	note := mcpHubNotification{
		JSONRPC: "2.0",
		Method:  clean,
		Params:  params,
	}
	raw, err := json.Marshal(note)
	if err != nil {
		return 0, err
	}
	ev := m.ensureReplay().Append("message", raw)
	note.seq = ev.Seq
	note.eventID = ev.ID
	note.raw = ev.Data
	uri := ""
	if clean == MCPNotifyResourcesUpdated {
		uri = mcpcore.ExtractNotificationURI(ev.Data)
	}
	resSubs := m.ensureResSubs()
	delivered := 0
	m.mu.Lock()
	for _, sub := range m.subs {
		if clean == MCPNotifyResourcesUpdated && !resSubs.ShouldDeliver(sub.sessionID, uri) {
			continue
		}
		if sub.send(note) {
			delivered++
		}
	}
	m.mu.Unlock()
	return delivered, nil
}

// Start launches the loopback-only HTTP + SSE MCP Hub v3 server and returns status + one-time Bearer token.
func (m *MCPHubV3) Start(mode string, port int) (MCPDaemonStatus, string, error) {
	if m == nil {
		return MCPDaemonStatus{}, "", errors.New("mcp daemon controller unavailable")
	}
	normMode := strings.TrimSpace(mode)
	if normMode == "" {
		normMode = MCPModeReadOnly
	}
	if normMode != MCPModeReadOnly && normMode != MCPModeInteractiveWrite {
		return m.Status(), "", fmt.Errorf("unsupported mcp hub mode %q", mode)
	}
	if port < 0 || port > 65535 {
		return m.Status(), "", fmt.Errorf("invalid loopback MCP port %d", port)
	}
	m.mu.Lock()
	if !m.owned {
		st := MCPDaemonStatus{Owned: false, Mode: normMode}
		m.mu.Unlock()
		return st, "", errors.New("daemon MCP ownership is disabled (set daemon.ownMCP=true)")
	}
	if m.running {
		m.mu.Unlock()
		return m.Status(), "", errors.New("daemon mcp hub v3 is already running")
	}
	m.mu.Unlock()

	buf := make([]byte, mcpHubTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return m.Status(), "", fmt.Errorf("generate mcp bearer token: %w", err)
	}
	token := hex.EncodeToString(buf)

	listenAddr := "127.0.0.1:0"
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
	hubURL := "http://" + ln.Addr().String() + "/mcp"

	mux := http.NewServeMux()
	mux.Handle("/mcp", m.rpcHandler(token))
	mux.Handle("/mcp/events", m.eventsHandler(token))

	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      0,
		IdleTimeout:       60 * time.Second,
	}

	m.mu.Lock()
	m.running = true
	m.mode = normMode
	m.port = boundPort
	m.url = hubURL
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
				m.lastErr = m.redact(serveErr.Error())
			}
			m.mu.Unlock()
		}
	}()

	return m.Status(), token, nil
}

// Stop shuts down the HTTP + SSE server, denies pending approvals, wipes the token, and closes SSE streams.
func (m *MCPHubV3) Stop() error {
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
	for id, sub := range m.subs {
		delete(m.subs, id)
		sub.close()
	}
	sessions := m.sessions
	replay := m.replay
	resSubs := m.resSubs
	m.mu.Unlock()
	if sessions != nil {
		sessions.clear()
	}
	if replay != nil {
		replay.Clear()
	}
	if resSubs != nil {
		resSubs.Clear()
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
