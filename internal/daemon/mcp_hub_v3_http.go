package daemon

import (
	"bytes"
	"context"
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

	"github.com/dev0hq/dev0/internal/mcpcore"
)

func (m *MCPHubV3) rpcHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !isLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := validateLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		presented, ok := parseBearerToken(r.Header.Get("Authorization"))
		if !ok || subtle.ConstantTimeCompare([]byte(presented), expected) != 1 {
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
			m.serveSSEStream(w, r)
			return
		case http.MethodDelete:
			m.handleDeleteSession(w, r)
			return
		case http.MethodPost:
		default:
			w.Header().Set("Allow", "GET, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
		r.Body = http.MaxBytesReader(w, r.Body, maxMCPHubHTTPBodyBytes)
		defer func() { _ = r.Body.Close() }()
		body, err := io.ReadAll(r.Body)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "failed to read request body", http.StatusBadRequest)
			return
		}
		body = bytes.TrimSpace(body)
		if len(body) == 0 {
			writeHubJSON(w, http.StatusBadRequest, map[string]any{
				"jsonrpc": "2.0",
				"id":      nil,
				"error":   map[string]any{"code": -32700, "message": "parse error"},
			})
			return
		}
		var peek struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params,omitempty"`
		}
		_ = json.Unmarshal(body, &peek)
		if peek.Method == "initialize" {
			proto := negotiateMCPProtocolVersion(peek.Params)
			newID, sErr := m.ensureSessions().create(proto)
			if sErr == nil {
				sessID = newID
				w.Header().Set(MCPSessionHeader, newID)
			}
		} else if sessID != "" {
			if !m.ensureSessions().touch(sessID) {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			w.Header().Set(MCPSessionHeader, sessID)
		}
		resp, notify := m.processRequestForSession(r.Context(), body, token, sessID)
		if notify {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if wantsSSEResponse(r.Header.Get("Accept")) {
			if err := writeHubSSEMessage(w, resp); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		writeHubJSON(w, http.StatusOK, resp)
	})
}

func (m *MCPHubV3) serveSSEStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sessID := strings.TrimSpace(r.Header.Get(MCPSessionHeader))
	if sessID != "" {
		if !m.ensureSessions().touch(sessID) {
			http.Error(w, "session not found", http.StatusNotFound)
			return
		}
	}
	ch, cancel, err := m.subscribeNotifyForSession(sessID)
	if err != nil {
		status := http.StatusServiceUnavailable
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	defer cancel()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Connection", "keep-alive")
	if sessID != "" {
		w.Header().Set(MCPSessionHeader, sessID)
	}
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	m.streamEventsLoop(w, flusher, r, sessID, ch)
}

func (m *MCPHubV3) streamEventsLoop(w http.ResponseWriter, flusher http.Flusher, r *http.Request, sessID string, ch <-chan mcpHubNotification) {
	resSubs := m.ensureResSubs()
	var maxReplayed uint64
	if lastID := strings.TrimSpace(r.Header.Get("Last-Event-ID")); lastID != "" {
		for _, ev := range m.ensureReplay().Since(lastID) {
			if ev.Seq > maxReplayed {
				maxReplayed = ev.Seq
			}
			if uri := mcpcore.ExtractNotificationURI(ev.Data); uri != "" && strings.Contains(string(ev.Data), MCPNotifyResourcesUpdated) {
				if !resSubs.ShouldDeliver(sessID, uri) {
					continue
				}
			}
			if _, err := w.Write(mcpcore.FormatSSEMessage(ev)); err != nil { //nolint:gosec // G705: text/event-stream JSON payload with X-Content-Type-Options: nosniff
				return
			}
			flusher.Flush()
		}
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case note, ok := <-ch:
			if !ok {
				return
			}
			if maxReplayed > 0 && note.seq > 0 && note.seq <= maxReplayed {
				continue
			}
			raw := note.raw
			if len(raw) == 0 {
				var err error
				raw, err = json.Marshal(note)
				if err != nil {
					continue
				}
			}
			frame := mcpcore.FormatSSEMessage(mcpcore.SSEEvent{
				Seq:   note.seq,
				ID:    note.eventID,
				Event: "message",
				Data:  raw,
			})
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (m *MCPHubV3) eventsHandler(token string) http.Handler {
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !isLoopbackRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: loopback only", http.StatusForbidden)
			return
		}
		if err := validateLoopbackHostOrigin(r); err != nil {
			http.Error(w, "forbidden: "+err.Error(), http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		presented, ok := parseBearerToken(r.Header.Get("Authorization"))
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
		m.streamEventsLoop(w, flusher, r, "", ch)
	})
}

func (m *MCPHubV3) subscribeNotify() (<-chan mcpHubNotification, func(), error) {
	return m.subscribeNotifyForSession("")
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
		proto := negotiateMCPProtocolVersion(req.Params)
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
			if err := m.relay.RequestApproval(ctx, p.Name, rawArgs, isProd, m.timeout); err != nil {
				m.backend.Audit(p.Name, mode, "denied", err.Error())
				return toolErr(err.Error()), false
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
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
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
	return ip != nil && (ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback))
}

func validateLoopbackHostOrigin(r *http.Request) error {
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

func parseBearerToken(authHeader string) (string, bool) {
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

func writeHubJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
