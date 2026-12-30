package app

import (
	"context"
	"errors"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
)

// DaemonOwnershipConfig mirrors the daemon runtime ownership toggles.
type DaemonOwnershipConfig struct {
	OwnProxy     bool `json:"ownProxy"`
	OwnTunnels   bool `json:"ownTunnels"`
	OwnScheduler bool `json:"ownScheduler"`
	OwnPTY       bool `json:"ownPty"`
	OwnMCP       bool `json:"ownMcp"`
	OwnDataPlane bool `json:"ownDataPlane"`
}

// DaemonOwnPTY reports whether daemon-owned persistent PTY tabs are enabled.
func DaemonOwnPTY(cfg config.DaemonConfig) bool {
	return cfg.Enabled && cfg.OwnPTY
}

// DaemonOwnMCP reports whether daemon-hosted loopback MCP Hub v4 is enabled.
func DaemonOwnMCP(cfg config.DaemonConfig) bool {
	return cfg.Enabled && cfg.OwnMCP
}

// DaemonOwnDataPlane reports whether the opt-in dev0d-hosted shared data plane is enabled.
func DaemonOwnDataPlane(cfg config.DaemonConfig) bool {
	return cfg.Enabled && cfg.OwnDataPlane
}

// DaemonOwnershipConfigFromConfig extracts ownership toggles from config.DaemonConfig.
func DaemonOwnershipConfigFromConfig(cfg config.DaemonConfig) DaemonOwnershipConfig {
	return DaemonOwnershipConfig{
		OwnProxy:     cfg.OwnProxy,
		OwnTunnels:   cfg.OwnTunnels,
		OwnScheduler: cfg.OwnScheduler,
		OwnPTY:       DaemonOwnPTY(cfg),
		OwnMCP:       DaemonOwnMCP(cfg),
		OwnDataPlane: DaemonOwnDataPlane(cfg),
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

// HeartbeatDaemonWindowLock renews a WindowSyncHub v3 connection lock lease via `window.lock.heartbeat`.
func HeartbeatDaemonWindowLock(ctx context.Context, endpoint, connID, windowID string, leaseTTLSeconds int) (daemon.ConnectionLockEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.ConnectionLockEntry{}, err
	}
	var out daemon.ConnectionLockEntry
	err = client.Call(ctx, "window.lock.heartbeat", map[string]any{
		"connId":          strings.TrimSpace(connID),
		"windowId":        strings.TrimSpace(windowID),
		"leaseTtlSeconds": leaseTTLSeconds,
	}, &out)
	return out, err
}

// ListDaemonWindowLocks returns live non-expired WindowSyncHub v3 connection locks via `window.lock.list`.
func ListDaemonWindowLocks(ctx context.Context, endpoint string) ([]daemon.ConnectionLockEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out []daemon.ConnectionLockEntry
	err = client.Call(ctx, "window.lock.list", nil, &out)
	return out, err
}

// PushDaemonWindowState pushes a WindowSyncHub v3 state patch strictly via `window.state.push`.
func PushDaemonWindowState(ctx context.Context, endpoint string, patch daemon.WindowStatePatch) (daemon.WindowState, int, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.WindowState{}, 0, err
	}
	var ack struct {
		State     daemon.WindowState `json:"state"`
		Delivered int                `json:"delivered"`
	}
	if err := client.Call(ctx, "window.state.push", patch, &ack); err != nil {
		return daemon.WindowState{}, 0, err
	}
	return ack.State, ack.Delivered, nil
}

// PinDaemonDBPoolTx pins an active transaction handle on poolID inside dev0d's DBPoolBroker v2.
func PinDaemonDBPoolTx(ctx context.Context, endpoint, poolID, txID string) (daemon.PoolEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.PoolEntry{}, err
	}
	var out daemon.PoolEntry
	err = client.Call(ctx, "db.pool.pin", map[string]string{
		"poolId": strings.TrimSpace(poolID),
		"txId":   strings.TrimSpace(txID),
	}, &out)
	return out, err
}

// UnpinDaemonDBPoolTx releases a pinned transaction handle from poolID inside dev0d's DBPoolBroker v2.
func UnpinDaemonDBPoolTx(ctx context.Context, endpoint, poolID, txID string) (daemon.PoolEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.PoolEntry{}, err
	}
	var out daemon.PoolEntry
	err = client.Call(ctx, "db.pool.unpin", map[string]string{
		"poolId": strings.TrimSpace(poolID),
		"txId":   strings.TrimSpace(txID),
	}, &out)
	return out, err
}

// EvictDaemonDBPoolForce evicts a pool via DBPoolBroker v2 `db.pool.evict_v2`, protecting
// pinned transactions unless force is true.
func EvictDaemonDBPoolForce(ctx context.Context, endpoint, poolID string, force bool) (bool, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return false, err
	}
	var ack struct {
		Evicted bool `json:"evicted"`
	}
	if err := client.Call(ctx, "db.pool.evict_v2", map[string]any{
		"poolId": strings.TrimSpace(poolID),
		"force":  force,
	}, &ack); err != nil {
		return false, err
	}
	return ack.Evicted, nil
}

// ReportDaemonDBPoolTelemetry reports live pool counters into DBPoolBroker v2 `db.pool.telemetry`.
func ReportDaemonDBPoolTelemetry(ctx context.Context, endpoint, poolID string, deltaQueries uint64, activeConns, idleConns int, memoryBytes int64) (daemon.PoolEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.PoolEntry{}, err
	}
	var out daemon.PoolEntry
	err = client.Call(ctx, "db.pool.telemetry", map[string]any{
		"poolId":       strings.TrimSpace(poolID),
		"deltaQueries": deltaQueries,
		"activeConns":  activeConns,
		"idleConns":    idleConns,
		"memoryBytes":  memoryBytes,
	}, &out)
	return out, err
}

// ReloadDaemonConfig calls dev0d IPC v8 `daemon.config.reload` to toggle ownership live without restarting dev0d.
func ReloadDaemonConfig(ctx context.Context, endpoint string) (map[string]bool, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out map[string]bool
	err = client.Call(ctx, "daemon.config.reload", nil, &out)
	return out, err
}

// QueryDaemonDataPlaneStatus calls dev0d IPC v8 `dataplane.status`.
func QueryDaemonDataPlaneStatus(ctx context.Context, endpoint string) (daemon.DataPlaneStatus, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.DataPlaneStatus{}, err
	}
	var out daemon.DataPlaneStatus
	err = client.Call(ctx, "dataplane.status", nil, &out)
	return out, err
}

// AttachDaemonDataPlanePool calls dev0d IPC v8 `dataplane.pool.attach`.
func AttachDaemonDataPlanePool(ctx context.Context, endpoint, poolID, consumerID string) (daemon.DataPlanePoolView, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.DataPlanePoolView{}, err
	}
	var out daemon.DataPlanePoolView
	err = client.Call(ctx, "dataplane.pool.attach", map[string]string{
		"poolId":     strings.TrimSpace(poolID),
		"consumerId": strings.TrimSpace(consumerID),
	}, &out)
	return out, err
}

// DetachDaemonDataPlanePool calls dev0d IPC v8 `dataplane.pool.detach`.
func DetachDaemonDataPlanePool(ctx context.Context, endpoint, poolID, consumerID string) error {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return err
	}
	return client.Call(ctx, "dataplane.pool.detach", map[string]string{
		"poolId":     strings.TrimSpace(poolID),
		"consumerId": strings.TrimSpace(consumerID),
	}, nil)
}

// RegisterDaemonDataPlaneStream calls dev0d IPC v8 `dataplane.stream.register`.
func RegisterDaemonDataPlaneStream(ctx context.Context, endpoint string, entry daemon.DataPlaneStreamEntry) (daemon.DataPlaneStreamEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return daemon.DataPlaneStreamEntry{}, err
	}
	var out daemon.DataPlaneStreamEntry
	err = client.Call(ctx, "dataplane.stream.register", entry, &out)
	return out, err
}

// UnregisterDaemonDataPlaneStream calls dev0d IPC v8 `dataplane.stream.unregister`.
func UnregisterDaemonDataPlaneStream(ctx context.Context, endpoint, streamID string) (bool, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return false, err
	}
	var ack struct {
		Removed bool `json:"removed"`
	}
	if err := client.Call(ctx, "dataplane.stream.unregister", map[string]string{
		"streamId": strings.TrimSpace(streamID),
	}, &ack); err != nil {
		return false, err
	}
	return ack.Removed, nil
}

// ListDaemonDataPlaneStreams calls dev0d IPC v8 `dataplane.stream.list`.
func ListDaemonDataPlaneStreams(ctx context.Context, endpoint, kindFilter string) ([]daemon.DataPlaneStreamEntry, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, err
	}
	var out []daemon.DataPlaneStreamEntry
	err = client.Call(ctx, "dataplane.stream.list", map[string]string{
		"kind": strings.TrimSpace(kindFilter),
	}, &out)
	return out, err
}

func daemonCall[T any](ctx context.Context, endpoint, method string, params any) (T, error) {
	var out T
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return out, err
	}
	err = client.Call(ctx, method, params, &out)
	return out, err
}

func daemonCreditStream(ctx context.Context, endpoint, method string, params any, initialCredits int) (*daemon.MuxConn, *daemon.MuxStream, error) {
	client, err := daemonIPCClient(endpoint)
	if err != nil {
		return nil, nil, err
	}
	return client.OpenCreditStream(ctx, method, params, initialCredits)
}

// ExecDaemonSQLQuery executes a SQL query through dev0d's live DBPoolBroker v3 data plane.
func ExecDaemonSQLQuery(ctx context.Context, endpoint string, req daemon.DataPlaneSQLQueryRequest) (daemon.DataPlaneSQLQueryResult, error) {
	return daemonCall[daemon.DataPlaneSQLQueryResult](ctx, endpoint, "dataplane.sql.query", req)
}

// StreamDaemonSQLQuery opens a credit-bounded IPC v8 `dataplane.sql.stream`.
func StreamDaemonSQLQuery(ctx context.Context, endpoint string, req daemon.DataPlaneSQLQueryRequest, initialCredits int) (*daemon.MuxConn, *daemon.MuxStream, error) {
	return daemonCreditStream(ctx, endpoint, "dataplane.sql.stream", req, initialCredits)
}

// ExecDaemonRedisCommand executes a Safe-Mode-validated Redis command inside dev0d.
func ExecDaemonRedisCommand(ctx context.Context, endpoint string, req daemon.DataPlaneRedisExecRequest) (daemon.DataPlaneRedisExecResult, error) {
	return daemonCall[daemon.DataPlaneRedisExecResult](ctx, endpoint, "dataplane.redis.exec", req)
}

// StreamDaemonRedisMonitor opens a credit-bounded IPC v8 `dataplane.redis.monitor` stream.
func StreamDaemonRedisMonitor(ctx context.Context, endpoint string, req daemon.DataPlaneRedisMonitorRequest, initialCredits int) (*daemon.MuxConn, *daemon.MuxStream, error) {
	return daemonCreditStream(ctx, endpoint, "dataplane.redis.monitor", req, initialCredits)
}

// StreamDaemonRedisPubSub opens a credit-bounded IPC v8 `dataplane.redis.pubsub` stream.
func StreamDaemonRedisPubSub(ctx context.Context, endpoint string, req daemon.DataPlaneRedisPubSubRequest, initialCredits int) (*daemon.MuxConn, *daemon.MuxStream, error) {
	return daemonCreditStream(ctx, endpoint, "dataplane.redis.pubsub", req, initialCredits)
}

// CancelDaemonDataPlaneStream cancels an active DB/Redis stream inside dev0d.
func CancelDaemonDataPlaneStream(ctx context.Context, endpoint, streamID string) (bool, error) {
	ack, err := daemonCall[struct {
		Removed bool `json:"removed"`
	}](ctx, endpoint, "dataplane.stream.cancel", map[string]string{"streamId": strings.TrimSpace(streamID)})
	return ack.Removed, err
}

// EvictDaemonDataPlanePool evicts a live DB/Redis pool hosted by dev0d's DataPlaneBroker.
func EvictDaemonDataPlanePool(ctx context.Context, endpoint, poolID string, force bool) (bool, error) {
	ack, err := daemonCall[struct {
		Evicted bool `json:"evicted"`
	}](ctx, endpoint, "dataplane.pool.evict", map[string]any{"poolId": strings.TrimSpace(poolID), "force": force})
	return ack.Evicted, err
}

// shouldFallbackDataPlaneErr reports whether a dev0d data-plane RPC error indicates the
// daemon is unreachable, shutting down, older, or does not currently own the data plane,
// allowing transparent fallback to in-process execution. Application/query/guard errors
// return false so they are surfaced directly to the caller.
func shouldFallbackDataPlaneErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, daemon.ErrDataPlaneNotOwned) {
		return true
	}
	var ipcErr *daemon.IPCError
	if errors.As(err, &ipcErr) {
		return ipcErr.Code == daemon.ErrCodeMethodNotFound ||
			ipcErr.Code == daemon.ErrCodeShutdown ||
			strings.Contains(ipcErr.Message, daemon.ErrDataPlaneNotOwned.Error()) ||
			strings.Contains(ipcErr.Message, "data plane executor unavailable")
	}
	// Dial / transport errors fall back cleanly to in-process execution.
	msg := err.Error()
	return !strings.Contains(msg, "blocked by") &&
		!strings.Contains(msg, "requires explicit confirmation") &&
		!strings.Contains(msg, "read-only lock")
}
