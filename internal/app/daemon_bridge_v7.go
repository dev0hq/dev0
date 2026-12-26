package app

import (
	"context"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
)

// DaemonOwnershipConfig mirrors the v7 daemon runtime ownership toggles from schemaVersion 6.
type DaemonOwnershipConfig struct {
	OwnProxy     bool `json:"ownProxy"`
	OwnTunnels   bool `json:"ownTunnels"`
	OwnScheduler bool `json:"ownScheduler"`
}

// DaemonOwnershipConfigFromConfig extracts ownership toggles from config.DaemonConfig.
func DaemonOwnershipConfigFromConfig(cfg config.DaemonConfig) DaemonOwnershipConfig {
	return DaemonOwnershipConfig{
		OwnProxy:     cfg.OwnProxy,
		OwnTunnels:   cfg.OwnTunnels,
		OwnScheduler: cfg.OwnScheduler,
	}
}

// DaemonOwnershipSnapshot summarizes daemon ownership state across proxy, tunnels, and jobs.
type DaemonOwnershipSnapshot struct {
	Reachable       bool                     `json:"reachable"`
	ProtocolVersion int                      `json:"protocolVersion,omitempty"`
	Proxy           daemon.ProxyOwnerStatus  `json:"proxy"`
	Tunnels         []daemon.TunnelRecord    `json:"tunnels,omitempty"`
	Jobs            []daemon.ScheduledJob    `json:"jobs,omitempty"`
	History         []daemon.JobHistoryEntry `json:"history,omitempty"`
	Error           string                   `json:"error,omitempty"`
}

func daemonIPCClient(endpoint string) (*daemon.Client, error) {
	ep := strings.TrimSpace(endpoint)
	if ep == "" {
		var err error
		ep, err = daemon.DefaultEndpoint()
		if err != nil {
			return nil, err
		}
	}
	return daemon.NewClient(ep, daemon.DefaultDialTimeout), nil
}

// GetDaemonOwnershipSnapshot queries dev0d IPC v6 ownership status for proxy, tunnels, and scheduled jobs.
func GetDaemonOwnershipSnapshot(ctx context.Context, endpoint string) DaemonOwnershipSnapshot {
	var out DaemonOwnershipSnapshot
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), daemonListTimeout)
		defer cancel()
	}
	st, err := client.Status(ctx)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Reachable = true
	out.ProtocolVersion = st.ProtocolVersion
	_ = client.Call(ctx, "proxy.status", nil, &out.Proxy)
	_ = client.Call(ctx, "tunnel.list", nil, &out.Tunnels)
	_ = client.Call(ctx, "jobs.list", nil, &out.Jobs)
	_ = client.Call(ctx, "jobs.history", map[string]any{"limit": 20}, &out.History)
	return out
}

// QueryDaemonProxyStatus calls dev0d IPC v6 `proxy.status`.
func QueryDaemonProxyStatus(ctx context.Context, endpoint string) (daemon.ProxyOwnerStatus, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.ProxyOwnerStatus{}, err
	}
	var out daemon.ProxyOwnerStatus
	err = client.Call(ctx, "proxy.status", nil, &out)
	return out, err
}

// ReloadDaemonProxy calls dev0d IPC v6 `proxy.reload`.
func ReloadDaemonProxy(ctx context.Context, endpoint string) (daemon.ProxyOwnerStatus, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.ProxyOwnerStatus{}, err
	}
	var out daemon.ProxyOwnerStatus
	err = client.Call(ctx, "proxy.reload", nil, &out)
	return out, err
}

// UpDaemonTunnel calls dev0d IPC v6 `tunnel.up`.
func UpDaemonTunnel(ctx context.Context, endpoint string, req daemon.TunnelUpRequest) (daemon.TunnelRecord, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.TunnelRecord{}, err
	}
	var out daemon.TunnelRecord
	err = client.Call(ctx, "tunnel.up", req, &out)
	return out, err
}

// DownDaemonTunnel calls dev0d IPC v6 `tunnel.down`.
func DownDaemonTunnel(ctx context.Context, endpoint, id string) (daemon.TunnelRecord, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.TunnelRecord{}, err
	}
	var out daemon.TunnelRecord
	err = client.Call(ctx, "tunnel.down", map[string]string{"id": strings.TrimSpace(id)}, &out)
	return out, err
}

// ListDaemonTunnels calls dev0d IPC v6 `tunnel.list`.
func ListDaemonTunnels(ctx context.Context, endpoint string) ([]daemon.TunnelRecord, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out []daemon.TunnelRecord
	err = client.Call(ctx, "tunnel.list", nil, &out)
	return out, err
}

// ListDaemonJobs calls dev0d IPC v6 `jobs.list`.
func ListDaemonJobs(ctx context.Context, endpoint string) ([]daemon.ScheduledJob, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out []daemon.ScheduledJob
	err = client.Call(ctx, "jobs.list", nil, &out)
	return out, err
}

// TriggerDaemonJob calls dev0d IPC v6 `jobs.trigger`.
func TriggerDaemonJob(ctx context.Context, endpoint, jobID string) (daemon.JobHistoryEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.JobHistoryEntry{}, err
	}
	var out daemon.JobHistoryEntry
	err = client.Call(ctx, "jobs.trigger", map[string]string{"jobId": strings.TrimSpace(jobID), "triggeredBy": "shell"}, &out)
	return out, err
}

// ListDaemonJobHistory calls dev0d IPC v6 `jobs.history`.
func ListDaemonJobHistory(ctx context.Context, endpoint, jobID string, limit int) ([]daemon.JobHistoryEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out []daemon.JobHistoryEntry
	err = client.Call(ctx, "jobs.history", map[string]any{"jobId": strings.TrimSpace(jobID), "limit": limit}, &out)
	return out, err
}

// UpsertDaemonDBPool reports non-secret DB pool metadata into dev0d's DBPoolBroker via `db.pool.upsert`.
func UpsertDaemonDBPool(ctx context.Context, endpoint string, entry daemon.PoolEntry) error {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return err
	}
	return client.Call(ctx, "db.pool.upsert", entry, nil)
}

// EvictDaemonDBPool evicts a DB connection pool entry from dev0d's DBPoolBroker via `db.pool.evict`.
func EvictDaemonDBPool(ctx context.Context, endpoint, poolID string) error {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return err
	}
	return client.Call(ctx, "db.pool.evict", map[string]string{"poolId": strings.TrimSpace(poolID)}, nil)
}

// AcquireDaemonWindowLock registers a DB/Redis/SSH window connection lock in dev0d via `window.lock.acquire`.
func AcquireDaemonWindowLock(ctx context.Context, endpoint string, entry daemon.ConnectionLockEntry) error {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return err
	}
	return client.Call(ctx, "window.lock.acquire", entry, nil)
}

// ReleaseDaemonWindowLock releases a DB/Redis/SSH window connection lock in dev0d via `window.lock.release`.
func ReleaseDaemonWindowLock(ctx context.Context, endpoint, connID, windowID string) (bool, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return false, err
	}
	var ack struct {
		Released bool `json:"released"`
	}
	if err := client.Call(ctx, "window.lock.release", map[string]string{
		"connId":   strings.TrimSpace(connID),
		"windowId": strings.TrimSpace(windowID),
	}, &ack); err != nil {
		return false, err
	}
	return ack.Released, nil
}
