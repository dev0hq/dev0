package app

import (
	"bufio"
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/dev0hq/dev0/internal/store"
)

const (
	// MCPModeReadOnly rejects all mutating MCP tool calls (default).
	MCPModeReadOnly = "read-only"
	// MCPModeInteractiveWrite permits mutating MCP tool calls only when ConfirmWrite returns true.
	MCPModeInteractiveWrite = "interactive-write"

	maxMCPHTTPBodyBytes = 1 << 20 // 1 MiB
	maxMCPScanBufBytes  = 4 << 20 // 4 MiB
)

// MCPPolicy controls whether mutating MCP tool calls are allowed.
// Enforcement fails closed: any mode other than "interactive-write", a nil ConfirmWrite callback,
// or a false/error confirmation result rejects mutating tool calls. Safe Mode guards remain active.
type MCPPolicy struct {
	Mode            string
	ConfirmWrite    func(tool string, args json.RawMessage) bool
	ConfirmWriteErr func(tool string, args json.RawMessage) error
}

// DefaultMCPPolicy returns the default strictly read-only MCP policy.
func DefaultMCPPolicy() MCPPolicy {
	return MCPPolicy{Mode: MCPModeReadOnly}
}

func (p MCPPolicy) normalizedMode() string {
	m := strings.TrimSpace(p.Mode)
	if m == "" {
		return MCPModeReadOnly
	}
	return m
}

// AllowCall enforces fail-closed policy checks before a tool executes.
func (p MCPPolicy) AllowCall(tool string, mutating bool, args json.RawMessage) error {
	if !mutating {
		return nil
	}
	mode := p.normalizedMode()
	if mode != MCPModeInteractiveWrite {
		return fmt.Errorf("mcp policy %q rejects mutating tool %q", mode, tool)
	}
	raw := bytes.TrimSpace(args)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	if p.ConfirmWriteErr != nil {
		return p.ConfirmWriteErr(tool, append(json.RawMessage(nil), raw...))
	}
	if p.ConfirmWrite == nil {
		return fmt.Errorf("mcp interactive-write requires ConfirmWrite callback for tool %q", tool)
	}
	if !p.ConfirmWrite(tool, append(json.RawMessage(nil), raw...)) {
		return fmt.Errorf("mcp write confirmation denied for tool %q", tool)
	}
	return nil
}

type mcpResourceSpec struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description"`
	MimeType    string `json:"mimeType"`
}

func mcpResources() []mcpResourceSpec {
	return []mcpResourceSpec{
		{
			URI:         "dev0://sites",
			Name:        "Local Sites",
			Description: "Discovered local .test sites (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://services",
			Name:        "Services Status",
			Description: "Live managed service and PHP pool statuses (JSON, secret-redacted).",
			MimeType:    "application/json",
		},
		{
			URI:         "dev0://logs/recent",
			Name:        "Recent Logs",
			Description: "Last 100 secret-redacted dev0 log entries (JSON).",
			MimeType:    "application/json",
		},
	}
}

type mcpPromptArg struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type mcpPromptSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Arguments   []mcpPromptArg `json:"arguments,omitempty"`
}

func mcpPrompts() []mcpPromptSpec {
	return []mcpPromptSpec{
		{
			Name:        "diagnose_site",
			Description: "Diagnose a local dev0 site using status, services, and recent logs.",
			Arguments: []mcpPromptArg{
				{
					Name:        "domain",
					Description: "Optional local site domain (for example, app.test).",
					Required:    false,
				},
			},
		},
		{
			Name:        "inspect_slow_query",
			Description: "Inspect a slow SQL query under read-only Safe Mode guidelines.",
			Arguments: []mcpPromptArg{
				{
					Name:        "connId",
					Description: "Saved database connection ID.",
					Required:    true,
				},
				{
					Name:        "sql",
					Description: "SQL query to analyze (read-only).",
					Required:    true,
				},
			},
		},
	}
}

func lookupMCPTool(name string) (mcpToolSpec, bool) {
	for _, spec := range mcpTools() {
		if spec.Name == name {
			return spec, true
		}
	}
	return mcpToolSpec{}, false
}

// ServeMCPWithPolicy runs the opt-in JSON-RPC 2.0 MCP server over stdio with policy enforcement.
func (a *App) ServeMCPWithPolicy(in io.Reader, out io.Writer, policy MCPPolicy) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), maxMCPScanBufBytes)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		resp, notify := a.processMCPFrame(line, policy)
		if notify {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (a *App) processMCPFrame(frame []byte, policy MCPPolicy) (mcpResponse, bool) {
	var req mcpRequest
	if err := json.Unmarshal(frame, &req); err != nil {
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      nil,
			Error:   &mcpError{Code: -32700, Message: "parse error"},
		}, false
	}
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		return mcpResponse{}, true
	}
	return a.handleMCPRequestWithPolicy(req, policy), false
}

func (a *App) handleMCPRequestWithPolicy(req mcpRequest, policy MCPPolicy) mcpResponse {
	switch req.Method {
	case "initialize":
		proto := negotiateAppMCPProtocolVersion(req.Params)
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": true},
					"resources": map[string]any{"subscribe": true},
					"prompts":   map[string]any{},
				},
				"serverInfo": map[string]any{"name": "dev0-mcp", "version": AppVersion},
			},
		}
	case "resources/subscribe", "resources/unsubscribe":
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{},
		}
	case "tools/list":
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"tools": a.listAllMCPTools()},
		}
	case "tools/call":
		if len(bytes.TrimSpace(req.Params)) == 0 {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		rawArgs := bytes.TrimSpace(p.Arguments)
		var argsMap map[string]any
		if len(rawArgs) > 0 && !bytes.Equal(rawArgs, []byte("null")) {
			if err := json.Unmarshal(rawArgs, &argsMap); err != nil {
				return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
			}
		}
		if strings.HasPrefix(p.Name, mcpPluginToolPrefix) {
			return a.handleFederatedPluginMCPTool(req.ID, p.Name, rawArgs, argsMap, policy)
		}
		if spec, ok := lookupMCPTool(p.Name); ok {
			if err := policy.AllowCall(spec.Name, spec.mutating, rawArgs); err != nil {
				a.recordMCPAudit(spec.Name, policy.normalizedMode(), "denied", err.Error())
				return mcpToolErrorResponse(req.ID, err)
			}
		}
		res, err := a.callMCPTool(p.Name, argsMap)
		if err != nil {
			a.recordMCPAudit(p.Name, policy.normalizedMode(), "error", err.Error())
			return mcpToolErrorResponse(req.ID, err)
		}
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			a.recordMCPAudit(p.Name, policy.normalizedMode(), "error", err.Error())
			return mcpToolErrorResponse(req.ID, err)
		}
		a.recordMCPAudit(p.Name, policy.normalizedMode(), "ok", "tool call succeeded")
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{{"type": "text", "text": store.Redact(string(raw))}},
			},
		}
	case "resources/list":
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"resources": a.listAllMCPResources()},
		}
	case "resources/read":
		if len(bytes.TrimSpace(req.Params)) == 0 {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.URI) == "" {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		uri := strings.TrimSpace(p.URI)
		payload, err := a.readMCPResource(uri)
		if err != nil {
			return mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpError{Code: -32002, Message: store.Redact(err.Error())},
			}
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpError{Code: -32603, Message: "internal error"},
			}
		}
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"contents": []map[string]any{
					{
						"uri":      uri,
						"mimeType": "application/json",
						"text":     store.Redact(string(raw)),
					},
				},
			},
		}
	case "prompts/list":
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  map[string]any{"prompts": append(mcpPrompts(), mcpV6Prompts()...)},
		}
	case "prompts/get":
		if len(bytes.TrimSpace(req.Params)) == 0 {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.Name) == "" {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		res, err := getMCPPrompt(strings.TrimSpace(p.Name), p.Arguments)
		if err != nil {
			return mcpResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &mcpError{Code: -32602, Message: store.Redact(err.Error())},
			}
		}
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result:  res,
		}
	default:
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &mcpError{Code: -32601, Message: "method not found: " + store.Redact(req.Method)},
		}
	}
}

func mcpToolErrorResponse(id any, err error) mcpResponse {
	return mcpResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"isError": true,
			"content": []map[string]any{{"type": "text", "text": store.Redact(err.Error())}},
		},
	}
}

func (a *App) readMCPResource(uri string) (any, error) {
	switch uri {
	case "dev0://sites":
		if stm := a.sitesMod(); stm != nil {
			sites := stm.ListSites()
			if sites != nil {
				return sites, nil
			}
		}
		return []any{}, nil
	case "dev0://services":
		return a.buildCLIStatus(), nil
	case "dev0://logs/recent":
		if a.logBuf != nil {
			entries := a.logBuf.Query("all", "all", "", 100)
			if entries != nil {
				return entries, nil
			}
		}
		return []any{}, nil
	default:
		if res, handled, err := a.readMCPV6Resource(uri); handled {
			return res, err
		}
		return nil, fmt.Errorf("resource not found: %s", uri)
	}
}

func getMCPPrompt(name string, args map[string]string) (map[string]any, error) {
	switch name {
	case "diagnose_site":
		domain := ""
		if args != nil {
			domain = strings.TrimSpace(args["domain"])
		}
		target := "the local dev0 sites"
		if domain != "" {
			target = fmt.Sprintf("local site %q", store.Redact(domain))
		}
		text := fmt.Sprintf(
			"Diagnose %s using read-only dev0 MCP resources and tools: read dev0://sites, dev0://services, and dev0://logs/recent, run doctor if needed, and summarize root causes plus next steps.",
			target,
		)
		return map[string]any{
			"description": "Diagnose a local dev0 site using status, services, and recent logs.",
			"messages": []map[string]any{
				{
					"role":    "user",
					"content": map[string]any{"type": "text", "text": text},
				},
			},
		}, nil
	case "inspect_slow_query":
		connID := ""
		sqlText := ""
		if args != nil {
			connID = strings.TrimSpace(args["connId"])
			sqlText = strings.TrimSpace(args["sql"])
		}
		if connID == "" || sqlText == "" {
			return nil, fmt.Errorf("connId and sql arguments are required")
		}
		text := fmt.Sprintf(
			"Inspect this SQL query on connection %q using read-only Safe Mode analysis (for example, EXPLAIN via db_query without mutating data). Identify missing indexes, full scans, and optimization options:\n\n%s",
			store.Redact(connID),
			store.Redact(sqlText),
		)
		return map[string]any{
			"description": "Inspect a slow SQL query under read-only Safe Mode guidelines.",
			"messages": []map[string]any{
				{
					"role":    "user",
					"content": map[string]any{"type": "text", "text": text},
				},
			},
		}, nil
	default:
		if res, handled, err := getMCPV6Prompt(name, args); handled {
			return res, err
		}
		return nil, fmt.Errorf("unknown prompt %q", name)
	}
}

// NewMCPLoopbackHandler returns an opt-in loopback-only Streamable HTTP handler for MCP JSON-RPC.
// It rejects empty tokens, non-loopback RemoteAddr values (127.0.0.1 / ::1 only), non-POST methods,
// invalid Bearer tokens (using constant-time comparison), and bodies exceeding 1 MiB.
// Tokens are kept strictly in memory and never persisted to disk or logs.
func (a *App) NewMCPLoopbackHandler(token string) http.Handler {
	return a.NewMCPLoopbackHandlerWithPolicy(token, DefaultMCPPolicy())
}

// NewMCPLoopbackHandlerWithPolicy is identical to NewMCPLoopbackHandler with an explicit MCPPolicy.
func (a *App) NewMCPLoopbackHandlerWithPolicy(token string, policy MCPPolicy) http.Handler {
	tokenValid := strings.TrimSpace(token) != ""
	expectedToken := []byte(token)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		if !isLoopbackRemoteAddr(r.RemoteAddr) {
			a.recordMCPAudit("mcp_http", policy.normalizedMode(), "denied", "rejected non-loopback client")
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := validateMCPLoopbackHostOrigin(r); err != nil {
			a.recordMCPAudit("mcp_http", policy.normalizedMode(), "denied", err.Error())
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if !tokenValid {
			a.recordMCPAudit("mcp_http", policy.normalizedMode(), "denied", "missing server bearer token")
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		presented, ok := bearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expectedToken) != 1 {
			a.recordMCPAudit("mcp_http", policy.normalizedMode(), "denied", "unauthorized bearer token")
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if !strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") {
				w.Header().Set("Allow", "GET, POST, DELETE")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			a.serveInProcessMCPSSE(w, r)
			return
		case http.MethodDelete:
			sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
			if sessID == "" {
				http.Error(w, "missing "+MCPSessionHeader+" header", http.StatusBadRequest)
				return
			}
			if !a.mcpHub().ensureSessions().delete(sessID) {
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

		r.Body = http.MaxBytesReader(w, r.Body, maxMCPHTTPBodyBytes)
		defer func() {
			_ = r.Body.Close()
		}()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		body = bytes.TrimSpace(body)
		if len(body) == 0 {
			writeMCPJSON(w, http.StatusBadRequest, mcpResponse{
				JSONRPC: "2.0",
				ID:      nil,
				Error:   &mcpError{Code: -32700, Message: "parse error"},
			})
			return
		}

		sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
		var peek struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		_ = json.Unmarshal(body, &peek)
		if peek.Method == "initialize" {
			proto := negotiateAppMCPProtocolVersion(peek.Params)
			if newID, sErr := a.mcpHub().ensureSessions().create(proto); sErr == nil {
				w.Header().Set(MCPSessionHeader, newID)
			}
		} else if sessID != "" {
			if !a.mcpHub().ensureSessions().touch(sessID) {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.Header().Set(MCPSessionHeader, sessID)
		}

		resp, notify := a.processMCPFrame(body, policy)
		if notify {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if mcpWantsSSEResponse(r.Header.Get("Accept")) {
			if err := writeMCPSSEMessage(w, resp); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		status := http.StatusOK
		if resp.Error != nil && resp.Error.Code == -32700 {
			status = http.StatusBadRequest
		}
		writeMCPJSON(w, status, resp)
	})
}

func isLoopbackHostHeader(rawHost string) bool {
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
	if ip == nil {
		return false
	}
	return ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback)
}

func validateMCPLoopbackHostOrigin(r *http.Request) error {
	if !isLoopbackHostHeader(r.Host) {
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
	if !isLoopbackHostHeader(u.Host) {
		return errors.New("rejected non-loopback Origin header")
	}
	return nil
}

func isLoopbackRemoteAddr(remoteAddr string) bool {
	raw := strings.TrimSpace(remoteAddr)
	if raw == "" {
		return false
	}
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback)
}

func bearerToken(authHeader string) (string, bool) {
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

func writeMCPJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
