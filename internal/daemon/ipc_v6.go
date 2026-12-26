package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// IPCv6Deps wires optional daemon runtime ownership controllers and WindowSyncHub v2 into Server.
type IPCv6Deps struct {
	Proxy     *ProxyOwner
	Tunnels   *TunnelOwner
	Scheduler *SchedulerOwner
	Hub       *WindowSyncHub
}

// ValidateIPCv6Version reports whether v is a supported IPC wire version (v7 or v8; v6 retired).
func ValidateIPCv6Version(v int) bool {
	return v >= MinProtocolVersion && v <= ProtocolVersion
}

// RegisterIPCv6Handlers registers IPC Protocol v6 ownership and window state RPC methods on s.
// Existing v5 handlers remain registered separately via RegisterIPCv5Handlers.
func RegisterIPCv6Handlers(s *Server, deps IPCv6Deps) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if deps.Proxy != nil {
		if err := s.Register("proxy.status", func(_ context.Context, _ json.RawMessage) (any, error) {
			return deps.Proxy.Status(), nil
		}); err != nil {
			return err
		}
		if err := s.Register("proxy.reload", func(ctx context.Context, _ json.RawMessage) (any, error) {
			return deps.Proxy.Reload(ctx)
		}); err != nil {
			return err
		}
	}
	if deps.Tunnels != nil {
		if err := s.Register("tunnel.up", func(ctx context.Context, params json.RawMessage) (any, error) {
			var req TunnelUpRequest
			if len(params) == 0 || json.Unmarshal(params, &req) != nil {
				return nil, errors.New("invalid tunnel.up params")
			}
			return deps.Tunnels.Up(ctx, req)
		}); err != nil {
			return err
		}
		if err := s.Register("tunnel.down", func(ctx context.Context, params json.RawMessage) (any, error) {
			var req struct {
				ID string `json:"id"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.ID) == "" {
				return nil, errors.New("tunnel id is required")
			}
			return deps.Tunnels.Down(ctx, req.ID)
		}); err != nil {
			return err
		}
		if err := s.Register("tunnel.list", func(_ context.Context, _ json.RawMessage) (any, error) {
			return deps.Tunnels.List(), nil
		}); err != nil {
			return err
		}
	}
	if deps.Scheduler != nil {
		if err := s.Register("jobs.list", func(_ context.Context, _ json.RawMessage) (any, error) {
			return deps.Scheduler.List(), nil
		}); err != nil {
			return err
		}
		if err := s.Register("jobs.trigger", func(ctx context.Context, params json.RawMessage) (any, error) {
			var req struct {
				JobID       string `json:"jobId"`
				TriggeredBy string `json:"triggeredBy,omitempty"`
			}
			if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.JobID) == "" {
				return nil, errors.New("jobId is required")
			}
			by := strings.TrimSpace(req.TriggeredBy)
			if by == "" {
				by = "ipc"
			}
			return deps.Scheduler.Trigger(ctx, req.JobID, by)
		}); err != nil {
			return err
		}
		if err := s.Register("jobs.history", func(_ context.Context, params json.RawMessage) (any, error) {
			var req struct {
				JobID string `json:"jobId,omitempty"`
				Limit int    `json:"limit,omitempty"`
			}
			if len(params) > 0 {
				if err := json.Unmarshal(params, &req); err != nil {
					return nil, errors.New("invalid jobs.history params")
				}
			}
			return deps.Scheduler.History(req.JobID, req.Limit), nil
		}); err != nil {
			return err
		}
	}
	if deps.Hub != nil {
		if err := s.Register("window.state.set", func(_ context.Context, params json.RawMessage) (any, error) {
			var patch WindowStatePatch
			if len(params) == 0 || json.Unmarshal(params, &patch) != nil {
				return nil, errors.New("invalid window.state.set params")
			}
			state, err := deps.Hub.SetState(patch)
			if err != nil {
				return nil, err
			}
			_ = s.Publish("window.state", state)
			return state, nil
		}); err != nil {
			return err
		}
		if err := s.Register("window.state.get", func(_ context.Context, _ json.RawMessage) (any, error) {
			return deps.Hub.GetState(), nil
		}); err != nil {
			return err
		}
	}
	return nil
}
