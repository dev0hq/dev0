package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
)

const (
	// EventServiceState is published by dev0d whenever a supervised service changes state.
	EventServiceState = "services:state"
	// EventLogLive is published by dev0d whenever a supervised service emits a log entry.
	EventLogLive = "logs:live"
)

// RuntimeHost abstracts the local service supervisor and bounded log buffer hosted by dev0d.
type RuntimeHost interface {
	ListStatuses() []services.ServiceStatus
	Start(id string) (services.ServiceStatus, error)
	Stop(id string) (services.ServiceStatus, error)
	Restart(id string) (services.ServiceStatus, error)
	StartAll() []services.ServiceStatus
	StopAll() []services.ServiceStatus
	RecentLogs(source string, limit int) []logs.Entry
}

// LogIndexHost optionally extends RuntimeHost with bounded rotating QueryLogsV2 support.
type LogIndexHost interface {
	QueryLogsV2(opts logs.QueryV2Options) ([]logs.Entry, error)
}

// ServiceStateEvent describes a service lifecycle transition published over IPC Protocol v4.
type ServiceStateEvent struct {
	ID        string `json:"id"`
	Event     string `json:"event"`
	Detail    string `json:"detail,omitempty"`
	Timestamp string `json:"timestamp"`
}

type serviceIDParams struct {
	ID string `json:"id"`
}

type recentLogsParams struct {
	Source string `json:"source,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// RegisterSupervisionHandlers registers service lifecycle, log query, and daemon shutdown RPCs on srv.
func RegisterSupervisionHandlers(srv *Server, host RuntimeHost, onShutdown func()) error {
	if srv == nil {
		return errors.New("daemon server cannot be nil")
	}
	if host != nil {
		registrations := []struct {
			method string
			fn     HandlerFunc
		}{
			{
				method: "services.list",
				fn: func(_ context.Context, _ json.RawMessage) (any, error) {
					return host.ListStatuses(), nil
				},
			},
			{
				method: "services.start",
				fn: func(_ context.Context, raw json.RawMessage) (any, error) {
					p, err := decodeServiceID(raw)
					if err != nil {
						return nil, err
					}
					return host.Start(p.ID)
				},
			},
			{
				method: "services.stop",
				fn: func(_ context.Context, raw json.RawMessage) (any, error) {
					p, err := decodeServiceID(raw)
					if err != nil {
						return nil, err
					}
					return host.Stop(p.ID)
				},
			},
			{
				method: "services.restart",
				fn: func(_ context.Context, raw json.RawMessage) (any, error) {
					p, err := decodeServiceID(raw)
					if err != nil {
						return nil, err
					}
					return host.Restart(p.ID)
				},
			},
			{
				method: "services.start_all",
				fn: func(_ context.Context, _ json.RawMessage) (any, error) {
					return host.StartAll(), nil
				},
			},
			{
				method: "services.stop_all",
				fn: func(_ context.Context, _ json.RawMessage) (any, error) {
					return host.StopAll(), nil
				},
			},
			{
				method: "logs.recent",
				fn: func(_ context.Context, raw json.RawMessage) (any, error) {
					var p recentLogsParams
					if len(raw) > 0 {
						if err := json.Unmarshal(raw, &p); err != nil {
							return nil, fmt.Errorf("invalid logs.recent params: %w", err)
						}
					}
					if p.Limit <= 0 {
						p.Limit = 100
					}
					if p.Limit > 500 {
						p.Limit = 500
					}
					return host.RecentLogs(strings.TrimSpace(p.Source), p.Limit), nil
				},
			},
		}
		for _, reg := range registrations {
			if err := srv.Register(reg.method, reg.fn); err != nil {
				return err
			}
		}
		if logIdx, ok := host.(LogIndexHost); ok {
			if err := srv.Register("logs.query_v2", func(_ context.Context, raw json.RawMessage) (any, error) {
				var opts logs.QueryV2Options
				if len(raw) > 0 {
					if err := json.Unmarshal(raw, &opts); err != nil {
						return nil, fmt.Errorf("invalid logs.query_v2 params: %w", err)
					}
				}
				return logIdx.QueryLogsV2(opts)
			}); err != nil {
				return err
			}
		}
	}

	if onShutdown != nil {
		if err := srv.Register("daemon.shutdown", func(_ context.Context, _ json.RawMessage) (any, error) {
			go func() {
				time.Sleep(25 * time.Millisecond)
				onShutdown()
			}()
			return map[string]any{"shuttingDown": true}, nil
		}); err != nil {
			return err
		}
	}
	return nil
}

func decodeServiceID(raw json.RawMessage) (serviceIDParams, error) {
	var p serviceIDParams
	if len(raw) == 0 {
		return p, errors.New("service id is required")
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("invalid service params: %w", err)
	}
	p.ID = strings.TrimSpace(p.ID)
	if p.ID == "" {
		return p, errors.New("service id is required")
	}
	return p, nil
}

// ListServices fetches current service statuses from dev0d.
func (c *Client) ListServices(ctx context.Context) ([]services.ServiceStatus, error) {
	var out []services.ServiceStatus
	err := c.Call(ctx, "services.list", nil, &out)
	return out, err
}

// StartService requests dev0d to start the named service.
func (c *Client) StartService(ctx context.Context, id string) (services.ServiceStatus, error) {
	var out services.ServiceStatus
	err := c.Call(ctx, "services.start", serviceIDParams{ID: strings.TrimSpace(id)}, &out)
	return out, err
}

// StopService requests dev0d to stop the named service.
func (c *Client) StopService(ctx context.Context, id string) (services.ServiceStatus, error) {
	var out services.ServiceStatus
	err := c.Call(ctx, "services.stop", serviceIDParams{ID: strings.TrimSpace(id)}, &out)
	return out, err
}

// RestartService requests dev0d to restart the named service.
func (c *Client) RestartService(ctx context.Context, id string) (services.ServiceStatus, error) {
	var out services.ServiceStatus
	err := c.Call(ctx, "services.restart", serviceIDParams{ID: strings.TrimSpace(id)}, &out)
	return out, err
}

// StartAllServices requests dev0d to start all auto-start services.
func (c *Client) StartAllServices(ctx context.Context) ([]services.ServiceStatus, error) {
	var out []services.ServiceStatus
	err := c.Call(ctx, "services.start_all", nil, &out)
	return out, err
}

// StopAllServices requests dev0d to stop all running services.
func (c *Client) StopAllServices(ctx context.Context) ([]services.ServiceStatus, error) {
	var out []services.ServiceStatus
	err := c.Call(ctx, "services.stop_all", nil, &out)
	return out, err
}

// RecentLogs queries dev0d's bounded redacted log ring buffer.
func (c *Client) RecentLogs(ctx context.Context, source string, limit int) ([]logs.Entry, error) {
	var out []logs.Entry
	err := c.Call(ctx, "logs.recent", recentLogsParams{Source: source, Limit: limit}, &out)
	return out, err
}

// QueryLogsV2 queries dev0d's 25 MiB rotating session log index with structured predicates.
func (c *Client) QueryLogsV2(ctx context.Context, opts logs.QueryV2Options) ([]logs.Entry, error) {
	var out []logs.Entry
	err := c.Call(ctx, "logs.query_v2", opts, &out)
	return out, err
}

// Shutdown asks dev0d to terminate gracefully.
func (c *Client) Shutdown(ctx context.Context) error {
	var out struct {
		ShuttingDown bool `json:"shuttingDown"`
	}
	return c.Call(ctx, "daemon.shutdown", nil, &out)
}
