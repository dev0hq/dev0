package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	// ProtocolVersion is the current Plugin Protocol v3 (bidirectional JSON-RPC 2.0).
	ProtocolVersion = 3
	// ProtocolVersionV2 is the legacy Plugin Protocol v2 adapter shim retained through v4.0.x.
	ProtocolVersionV2 = 2

	// MethodPluginHello negotiates Plugin Protocol v3 capabilities with v2 fallback.
	MethodPluginHello = "plugin.hello"
	// MethodHostQuery allows a v3 plugin to pull redacted host snapshots on demand.
	MethodHostQuery = "host.query"
	// MethodUIPanelUpdate is a v3 plugin-to-host notification streaming validated panel updates.
	MethodUIPanelUpdate = "ui.panel.update"

	// JSON-RPC error codes for inbound plugin requests.
	rpcErrInvalidParams    = -32602
	rpcErrMethodNotFound   = -32601
	rpcErrCapabilityDenied = -32003
	rpcErrInternal         = -32603
)

// RPCNotification represents a newline-delimited JSON-RPC 2.0 notification (no ID).
type RPCNotification struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// InboundRequestHandler handles a JSON-RPC 2.0 request initiated by a Protocol v3 plugin.
type InboundRequestHandler func(ctx context.Context, req RPCRequest) (any, *RPCError)

// InboundNotificationHandler handles a JSON-RPC 2.0 notification emitted by a Protocol v3 plugin.
type InboundNotificationHandler func(method string, params json.RawMessage)

// HostQueryRequest is sent by a v3 plugin calling `host.query` to fetch redacted snapshots.
type HostQueryRequest struct {
	Scope string `json:"scope"` // "sites" | "services" | "logs"
	Limit int    `json:"limit,omitempty"`
}

// HostQueryHandler resolves an authorized, redacted `host.query` request for pluginID.
type HostQueryHandler func(ctx context.Context, pluginID string, req HostQueryRequest) (any, error)

// PanelUpdateHandler receives validated streaming `ui.panel.update` notifications from a v3 plugin.
type PanelUpdateHandler func(pluginID string, schema PluginPanelSchema)

// HelloParams is sent by the host during `plugin.hello` protocol negotiation.
type HelloParams struct {
	ProtocolVersion    int      `json:"protocolVersion"`
	MinProtocolVersion int      `json:"minProtocolVersion"`
	Capabilities       []string `json:"capabilities"`
}

// HelloResult is returned by a v3 plugin responding to `plugin.hello`.
type HelloResult struct {
	ProtocolVersion int      `json:"protocolVersion"`
	Features        []string `json:"features,omitempty"`
}

// RequiredCapabilityForHostQuery maps a `host.query` scope to its required approved capability.
func RequiredCapabilityForHostQuery(scope string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "sites":
		return CapReadSites, nil
	case "services":
		return CapReadServices, nil
	case "logs":
		return CapReadLogs, nil
	default:
		return "", fmt.Errorf("unsupported host.query scope %q (use sites, services, or logs)", scope)
	}
}

// AuthorizeHostQuery validates req and enforces that grantedCaps contains the required read:* capability.
func AuthorizeHostQuery(grantedCaps []string, rawParams json.RawMessage) (HostQueryRequest, string, *RPCError) {
	var req HostQueryRequest
	if len(rawParams) == 0 {
		return HostQueryRequest{}, "", &RPCError{Code: rpcErrInvalidParams, Message: "host.query params required"}
	}
	if err := json.Unmarshal(rawParams, &req); err != nil {
		return HostQueryRequest{}, "", &RPCError{Code: rpcErrInvalidParams, Message: "invalid host.query params"}
	}
	req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	needCap, err := RequiredCapabilityForHostQuery(req.Scope)
	if err != nil {
		return HostQueryRequest{}, "", &RPCError{Code: rpcErrInvalidParams, Message: err.Error()}
	}
	if !slices.Contains(grantedCaps, needCap) {
		return HostQueryRequest{}, "", &RPCError{
			Code:    rpcErrCapabilityDenied,
			Message: fmt.Sprintf("plugin capability %q denied for host.query scope %q", needCap, req.Scope),
		}
	}
	return req, needCap, nil
}

// NegotiateProtocol performs a `plugin.hello` handshake with a running plugin.
// If the plugin is a legacy Protocol v2 plugin (returning -32601 method not found or omitting
// protocolVersion >= 3), it cleanly activates the Protocol v2 adapter shim without failing.
func (s *Supervisor) NegotiateProtocol(ctx context.Context, id string) (int, error) {
	mp, ok := s.get(id)
	if !ok {
		return 0, fmt.Errorf("plugin %q is not running", id)
	}
	raw, err := mp.client.CallRaw(ctx, MethodPluginHello, HelloParams{
		ProtocolVersion:    ProtocolVersion,
		MinProtocolVersion: ProtocolVersionV2,
		Capabilities:       append([]string(nil), mp.plugin.Manifest.Capabilities...),
	})
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && rpcErr.Code == rpcErrMethodNotFound {
			mp.mu.Lock()
			mp.protocolVersion = ProtocolVersionV2
			mp.mu.Unlock()
			return ProtocolVersionV2, nil
		}
		return 0, err
	}
	var res HelloResult
	if uerr := json.Unmarshal(raw, &res); uerr == nil && res.ProtocolVersion == ProtocolVersion {
		mp.mu.Lock()
		mp.protocolVersion = ProtocolVersion
		mp.mu.Unlock()
		return ProtocolVersion, nil
	}
	// Legacy v2 adapter shim fallback.
	mp.mu.Lock()
	mp.protocolVersion = ProtocolVersionV2
	mp.mu.Unlock()
	return ProtocolVersionV2, nil
}

// LatestPanelSchema returns the most recent validated `ui.panel.update` schema streamed by a running v3 plugin.
func (s *Supervisor) LatestPanelSchema(id string) (PluginPanelSchema, bool) {
	mp, ok := s.get(id)
	if !ok {
		return PluginPanelSchema{}, false
	}
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.latestPanel == nil {
		return PluginPanelSchema{}, false
	}
	return *mp.latestPanel, true
}
