package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// MCPDaemonStatus reports daemon-hosted MCP Hub v3 status over IPC v7.
type MCPDaemonStatus struct {
	Owned             bool   `json:"owned"`
	Running           bool   `json:"running"`
	URL               string `json:"url,omitempty"`
	Mode              string `json:"mode,omitempty"`
	ApproverConnected bool   `json:"approverConnected"`
	ApproverCount     int    `json:"approverCount"`
	Error             string `json:"error,omitempty"`
}

// MCPDaemonHandler abstracts an optional daemon-hosted MCP Hub v3 controller.
type MCPDaemonHandler interface {
	Status() MCPDaemonStatus
	RegisterApprover(windowID string) (int, error)
	UnregisterApprover(windowID string) int
	Notify(method string, params json.RawMessage) (int, error)
}

// IPCv7Deps wires IPC Protocol v7 extensions (WindowSyncHub v3, DBPoolBroker v2, optional MCP Hub v3).
type IPCv7Deps struct {
	Hub    *WindowSyncHub
	Broker *DBPoolBroker
	MCP    MCPDaemonHandler
}

// ValidateIPCv7Version reports whether v is a supported IPC wire version (v7 or v8; v6 retired).
func ValidateIPCv7Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// RegisterIPCv7Handlers registers IPC Protocol v7 RPC handlers on s.
// Existing v6 handlers remain registered separately via RegisterIPCv5Handlers / RegisterIPCv6Handlers.
func RegisterIPCv7Handlers(s *Server, deps IPCv7Deps) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if deps.Hub != nil {
		if err := RegisterWindowSyncV3Handlers(s, deps.Hub); err != nil {
			return err
		}
	}
	if deps.Broker != nil {
		if err := RegisterDBPoolBrokerV2Handlers(s, deps.Broker); err != nil {
			return err
		}
	}
	if deps.MCP != nil {
		if err := s.Register("mcp.status", func(_ context.Context, _ json.RawMessage) (any, error) {
			return deps.MCP.Status(), nil
		}); err != nil {
			return err
		}
		if err := s.Register("mcp.approver.register", func(_ context.Context, params json.RawMessage) (any, error) {
			var req struct {
				WindowID string `json:"windowId"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.WindowID) == "" {
				return nil, errors.New("windowId is required")
			}
			count, err := deps.MCP.RegisterApprover(strings.TrimSpace(req.WindowID))
			if err != nil {
				return nil, err
			}
			_, _ = s.PublishStrict("mcp.approver", map[string]any{"windowId": strings.TrimSpace(req.WindowID), "count": count, "connected": count > 0})
			return map[string]any{"registered": true, "approverCount": count, "approverConnected": count > 0}, nil
		}); err != nil {
			return err
		}
		if err := s.Register("mcp.approver.unregister", func(_ context.Context, params json.RawMessage) (any, error) {
			var req struct {
				WindowID string `json:"windowId"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.WindowID) == "" {
				return nil, errors.New("windowId is required")
			}
			count := deps.MCP.UnregisterApprover(strings.TrimSpace(req.WindowID))
			_, _ = s.PublishStrict("mcp.approver", map[string]any{"windowId": strings.TrimSpace(req.WindowID), "count": count, "connected": count > 0})
			return map[string]any{"unregistered": true, "approverCount": count, "approverConnected": count > 0}, nil
		}); err != nil {
			return err
		}
		if err := s.Register("mcp.notify", func(_ context.Context, params json.RawMessage) (any, error) {
			var req struct {
				Method string          `json:"method"`
				Params json.RawMessage `json:"params,omitempty"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil {
				return nil, errors.New("invalid mcp.notify params")
			}
			method := strings.TrimSpace(req.Method)
			if method != "notifications/tools/list_changed" && method != "notifications/resources/updated" {
				return nil, fmt.Errorf("unsupported mcp notification method %q", method)
			}
			delivered, err := deps.MCP.Notify(method, req.Params)
			if err != nil {
				return nil, err
			}
			_, pubErr := s.PublishStrict("mcp.notification", map[string]any{"method": method, "params": req.Params})
			if pubErr != nil {
				return nil, pubErr
			}
			return map[string]any{"method": method, "delivered": delivered}, nil
		}); err != nil {
			return err
		}
		if approvalHandler, ok := deps.MCP.(MCPApprovalHandler); ok {
			if err := s.Register("mcp.approval.pending", func(_ context.Context, _ json.RawMessage) (any, error) {
				return approvalHandler.ListPendingApprovals(), nil
			}); err != nil {
				return err
			}
			if err := s.Register("mcp.approval.resolve", func(_ context.Context, params json.RawMessage) (any, error) {
				var req struct {
					ID      string `json:"id"`
					Approve bool   `json:"approve"`
				}
				if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.ID) == "" {
					return nil, errors.New("approval id is required")
				}
				if err := approvalHandler.ResolveApproval(strings.TrimSpace(req.ID), req.Approve); err != nil {
					return nil, err
				}
				return map[string]any{"resolved": true, "id": strings.TrimSpace(req.ID), "approved": req.Approve}, nil
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
