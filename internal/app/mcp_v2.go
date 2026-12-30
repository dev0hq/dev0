package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/dev0hq/dev0/internal/mcpcore"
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
	src := mcpcore.AllPrompts()
	out := make([]mcpPromptSpec, len(src))
	for i, p := range src {
		args := make([]mcpPromptArg, len(p.Arguments))
		for j, a := range p.Arguments {
			args[j] = mcpPromptArg{
				Name:        a.Name,
				Description: a.Description,
				Required:    a.Required,
			}
		}
		out[i] = mcpPromptSpec{
			Name:        p.Name,
			Description: p.Description,
			Arguments:   args,
		}
	}
	return out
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
	return a.processMCPFrameWithSession(frame, policy, "")
}

func (a *App) processMCPFrameWithSession(frame []byte, policy MCPPolicy, sessionID string) (mcpResponse, bool) {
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
	return a.handleMCPRequestWithSession(req, policy, sessionID), false
}

func (a *App) handleMCPRequestWithPolicy(req mcpRequest, policy MCPPolicy) mcpResponse {
	return a.handleMCPRequestWithSession(req, policy, "")
}

func (a *App) handleMCPRequestWithSession(req mcpRequest, policy MCPPolicy, sessionID string) mcpResponse {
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
	case "resources/subscribe":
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
		if !mcpcore.IsKnownResourceURI(uri) {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32002, Message: "resource not found: " + store.Redact(uri)}}
		}
		if err := a.mcpHub().ensureResSubs().Subscribe(sessionID, uri); err != nil {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: store.Redact(err.Error())}}
		}
		return mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "resources/unsubscribe":
		if len(bytes.TrimSpace(req.Params)) == 0 {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		var p struct {
			URI string `json:"uri"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || strings.TrimSpace(p.URI) == "" {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: "invalid params"}}
		}
		if err := a.mcpHub().ensureResSubs().Unsubscribe(sessionID, strings.TrimSpace(p.URI)); err != nil {
			return mcpResponse{JSONRPC: "2.0", ID: req.ID, Error: &mcpError{Code: -32602, Message: store.Redact(err.Error())}}
		}
		return mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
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
			Result:  map[string]any{"prompts": mcpPrompts()},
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
	return mcpcore.RenderPrompt(name, args, store.Redact)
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
	h := a.mcpHub()
	return mcpcore.StreamableHTTPHandler(mcpcore.StreamableHTTPConfig{
		Token:              token,
		MaxBodyBytes:       maxMCPHTTPBodyBytes,
		Sessions:           h.ensureSessions().core,
		Replay:             h.ensureReplay(),
		ResSubs:            h.ensureResSubs(),
		ClearWriteDeadline: true,
		OnAuthDenied: func(reason string) {
			a.recordMCPAudit("mcp_http", policy.normalizedMode(), "denied", reason)
		},
		ProcessFrame: func(_ context.Context, body []byte, _ string, sessID string) (any, bool, int) {
			resp, notify := a.processMCPFrameWithSession(body, policy, sessID)
			status := http.StatusOK
			if resp.Error != nil && resp.Error.Code == -32700 {
				status = http.StatusBadRequest
			}
			return resp, notify, status
		},
		Subscribe: h.subscribeCoreNotify,
	})
}
