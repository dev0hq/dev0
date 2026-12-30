package daemon

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/dev0hq/dev0/internal/mcpcore"
)

// MCPSessionRuleConsumer is optionally implemented by MCPBackend instances that store
// non-prod session approval rules (such as dev0d's DaemonMCPWiring backend).
type MCPSessionRuleConsumer interface {
	TryConsumeSessionRule(tool string, rawArgs json.RawMessage, isProd bool) bool
}

func (m *MCPHubV3) tryConsumeSessionRule(tool string, rawArgs json.RawMessage, isProd bool) bool {
	if m == nil || m.backend == nil || isProd || !m.HasApprover() {
		return false
	}
	consumer, ok := m.backend.(MCPSessionRuleConsumer)
	if !ok {
		return false
	}
	return consumer.TryConsumeSessionRule(tool, rawArgs, isProd)
}

func (m *MCPHubV3) rpcHandler(token string) http.Handler {
	sessions := m.ensureSessions()
	return mcpcore.StreamableHTTPHandler(mcpcore.StreamableHTTPConfig{
		Token:        token,
		MaxBodyBytes: maxMCPHubHTTPBodyBytes,
		SessionOps: mcpcore.SessionOps{
			Create: sessions.create,
			Touch:  sessions.touch,
			Delete: sessions.delete,
		},
		Replay:  m.ensureReplay(),
		ResSubs: m.ensureResSubs(),
		ProcessFrame: func(ctx context.Context, body []byte, tok, sessID string) (any, bool, int) {
			resp, notify := m.processRequestForSession(ctx, body, tok, sessID)
			return resp, notify, http.StatusOK
		},
		Subscribe: m.subscribeCoreNotify,
	})
}

func (m *MCPHubV3) subscribeCoreNotify(sessionID string) (string, <-chan mcpcore.Notification, func(), error) {
	subKey, isStateless := m.ensureResSubs().ResolveConnKey(sessionID)
	attachID := subKey
	if isStateless {
		attachID = ""
	}
	src, cancelSrc, err := m.subscribeNotifyForSession(attachID)
	if err != nil {
		return "", nil, nil, err
	}
	if isStateless {
		// Override the empty sessionID recorded on the underlying sub with the unique stateless key
		// so resources/subscribe filtering stays isolated per connection.
		m.mu.Lock()
		for _, sub := range m.subs {
			if sub.ch == src {
				sub.sessionID = subKey
				break
			}
		}
		m.mu.Unlock()
	}
	out := make(chan mcpcore.Notification, mcpHubNotifyQueueSize)
	done := make(chan struct{})
	go func() {
		defer close(out)
		for {
			select {
			case <-done:
				return
			case note, ok := <-src:
				if !ok {
					return
				}
				mapped := mcpcore.Notification{
					JSONRPC: note.JSONRPC,
					Method:  note.Method,
					Params:  note.Params,
					Seq:     note.seq,
					EventID: note.eventID,
					Raw:     note.raw,
				}
				select {
				case out <- mapped:
				case <-done:
					return
				}
			}
		}
	}()
	return subKey, out, func() {
		select {
		case <-done:
		default:
			close(done)
		}
		cancelSrc()
		if isStateless {
			m.ensureResSubs().DeleteSession(subKey)
		}
	}, nil
}

func (m *MCPHubV3) eventsHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !mcpcore.IsLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := mcpcore.ValidateLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		presented, ok := mcpcore.ParseBearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Error(w, "legacy /mcp/events SSE endpoint retired in v10.0.0; use GET /mcp with Accept: text/event-stream and Last-Event-ID", http.StatusGone)
	})
}

func (m *MCPHubV3) processRequestForSession(ctx context.Context, frame []byte, token, sessionID string) (map[string]any, bool) {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      any             `json:"id,omitempty"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params,omitempty"`
	}
	if err := json.Unmarshal(frame, &req); err != nil {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "parse error"},
		}, false
	}
	if req.ID == nil && strings.HasPrefix(req.Method, "notifications/") {
		return nil, true
	}
	errResp := func(code int, msg string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"error":   map[string]any{"code": code, "message": m.scrub(msg, token)},
		}
	}
	toolErr := func(msg string) map[string]any {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": m.scrub(msg, token)}},
			},
		}
	}

	ver := "dev0d"
	if m.backend != nil && strings.TrimSpace(m.backend.Version()) != "" {
		ver = m.backend.Version()
	}

	switch req.Method {
	case "initialize":
		proto := mcpcore.NegotiateProtocolVersion(req.Params)
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"protocolVersion": proto,
				"capabilities": map[string]any{
					"tools":     map[string]any{"listChanged": true},
					"resources": map[string]any{"subscribe": true},
					"prompts":   map[string]any{},
				},
				"serverInfo": map[string]any{"name": "dev0d-mcp", "version": ver},
			},
		}, false
	case "resources/subscribe":
		var p struct {
			URI string `json:"uri"`
		}
		if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &p) != nil || strings.TrimSpace(p.URI) == "" {
			return errResp(-32602, "invalid params"), false
		}
		uri := strings.TrimSpace(p.URI)
		if !m.isKnownResourceURI(uri) {
			return errResp(-32002, "resource not found: "+uri), false
		}
		if err := m.ensureResSubs().Subscribe(sessionID, uri); err != nil {
			return errResp(-32602, err.Error()), false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}, false
	case "resources/unsubscribe":
		var p struct {
			URI string `json:"uri"`
		}
		if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &p) != nil || strings.TrimSpace(p.URI) == "" {
			return errResp(-32602, "invalid params"), false
		}
		if err := m.ensureResSubs().Unsubscribe(sessionID, strings.TrimSpace(p.URI)); err != nil {
			return errResp(-32602, err.Error()), false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}}, false
	case "tools/list":
		if m.backend == nil {
			return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": []MCPToolSpec{}}}, false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"tools": m.backend.ListTools()}}, false
	case "tools/call":
		if m.backend == nil {
			return toolErr("mcp backend unavailable"), false
		}
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &p) != nil || strings.TrimSpace(p.Name) == "" {
			return errResp(-32602, "invalid params"), false
		}
		var argsMap map[string]any
		rawArgs := bytes.TrimSpace(p.Arguments)
		if len(rawArgs) > 0 && !bytes.Equal(rawArgs, []byte("null")) {
			if err := json.Unmarshal(rawArgs, &argsMap); err != nil {
				return errResp(-32602, "invalid params"), false
			}
		}
		var mutating bool
		for _, spec := range m.backend.ListTools() {
			if spec.Name == p.Name {
				mutating = spec.Mutating
				break
			}
		}
		m.mu.Lock()
		mode := m.mode
		m.mu.Unlock()
		if mutating {
			if mode != MCPModeInteractiveWrite {
				msg := fmt.Sprintf("mcp policy %q rejects mutating tool %q", mode, p.Name)
				m.backend.Audit(p.Name, mode, "denied", msg)
				return toolErr(msg), false
			}
			isProd := m.backend.IsProdCall(p.Name, rawArgs)
			if !m.tryConsumeSessionRule(p.Name, rawArgs, isProd) {
				if err := m.relay.RequestApproval(ctx, p.Name, rawArgs, isProd, m.timeout); err != nil {
					m.backend.Audit(p.Name, mode, "denied", err.Error())
					return toolErr(err.Error()), false
				}
			}
		}
		res, err := m.backend.CallTool(ctx, p.Name, argsMap)
		if err != nil {
			m.backend.Audit(p.Name, mode, "error", err.Error())
			return toolErr(err.Error()), false
		}
		raw, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return toolErr("marshal tool result failed"), false
		}
		m.backend.Audit(p.Name, mode, "ok", "tool call succeeded")
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": m.scrub(string(raw), token)}},
			},
		}, false
	case "resources/list":
		if m.backend == nil {
			return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resources": []MCPResourceSpec{}}}, false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resources": m.backend.ListResources()}}, false
	case "resources/read":
		if m.backend == nil {
			return errResp(-32002, "mcp backend unavailable"), false
		}
		var p struct {
			URI string `json:"uri"`
		}
		if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &p) != nil || strings.TrimSpace(p.URI) == "" {
			return errResp(-32602, "invalid params"), false
		}
		payload, err := m.backend.ReadResource(ctx, strings.TrimSpace(p.URI))
		if err != nil {
			return errResp(-32002, err.Error()), false
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return errResp(-32603, "internal error"), false
		}
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"contents": []map[string]any{{
					"uri":      strings.TrimSpace(p.URI),
					"mimeType": "application/json",
					"text":     m.scrub(string(raw), token),
				}},
			},
		}, false
	case "prompts/list":
		if m.backend == nil {
			return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"prompts": []MCPPromptSpec{}}}, false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"prompts": m.backend.ListPrompts()}}, false
	case "prompts/get":
		if m.backend == nil {
			return errResp(-32602, "mcp backend unavailable"), false
		}
		var p struct {
			Name      string            `json:"name"`
			Arguments map[string]string `json:"arguments"`
		}
		if len(bytes.TrimSpace(req.Params)) == 0 || json.Unmarshal(req.Params, &p) != nil || strings.TrimSpace(p.Name) == "" {
			return errResp(-32602, "invalid params"), false
		}
		res, err := m.backend.GetPrompt(strings.TrimSpace(p.Name), p.Arguments)
		if err != nil {
			return errResp(-32602, err.Error()), false
		}
		return map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": res}, false
	default:
		return errResp(-32601, "method not found: "+req.Method), false
	}
}
