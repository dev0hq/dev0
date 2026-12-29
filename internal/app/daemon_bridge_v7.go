package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/pty"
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

type daemonPTYAttach struct {
	client   *daemon.Client
	clientID string
	conn     *daemon.MuxConn
	stream   *daemon.MuxStream
	cancel   context.CancelFunc
	batch    *ptyBatchEmitter
}

func (m *TerminalModule) resolveDaemonPTYClient(deps Deps) (*daemon.Client, bool) {
	m.mu.RLock()
	ep := strings.TrimSpace(m.daemonEndpoint)
	force := m.daemonPTYForce
	m.mu.RUnlock()
	enabled := DaemonOwnPTY(deps.GetConfig().Daemon)
	if force != nil {
		enabled = *force
	}
	if !enabled {
		return nil, false
	}
	if ep == "" {
		resolved, err := daemon.DefaultEndpoint()
		if err != nil {
			return nil, false
		}
		ep = resolved
	}
	return daemon.NewClient(ep, daemon.DefaultDialTimeout), true
}

func (m *TerminalModule) getRemotePTY(id string) *daemonPTYAttach {
	m.mu.RLock()
	r := m.remotePTYs[id]
	m.mu.RUnlock()
	return r
}

func detachDaemonPTYHandle(id string, r *daemonPTYAttach) {
	if r == nil {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	if r.stream != nil {
		r.stream.Close()
	}
	if r.conn != nil {
		_ = r.conn.Close()
	}
	if r.batch != nil {
		r.batch.Close()
	}
	if r.client != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = r.client.DetachPTY(ctx, daemon.PTYAttachParams{ID: id, ClientID: r.clientID})
		cancel()
	}
}

func attachDaemonPTY(m *TerminalModule, client *daemon.Client, deps Deps, sessionID, workDir, shell string, env []string, cols, rows int, batch *ptyBatchEmitter) error {
	ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
	defer cancel()
	att, err := client.AttachPTY(ctx, daemon.PTYAttachParams{ID: sessionID, Cols: cols, Rows: rows})
	if err != nil {
		cfg := deps.GetConfig()
		_, cErr := client.CreatePTY(ctx, daemon.PTYCreateParams{
			ID:       sessionID,
			Shell:    shell,
			WorkDir:  workDir,
			Overlay:  strings.TrimSpace(cfg.ActiveOverlay),
			SafeMode: cfg.SafeModeDefault,
			Cols:     cols,
			Rows:     rows,
			Env:      env,
		})
		if cErr != nil {
			return cErr
		}
		att, err = client.AttachPTY(ctx, daemon.PTYAttachParams{ID: sessionID, Cols: cols, Rows: rows})
		if err != nil {
			_ = client.KillPTY(ctx, sessionID)
			return err
		}
	}
	clientID := strings.TrimSpace(att.ClientID)
	sCtx, sCancel := context.WithCancel(context.Background())
	muxConn, muxStream, err := client.StreamPTY(sCtx, daemon.PTYAttachParams{ID: sessionID, ClientID: clientID, Cols: cols, Rows: rows})
	if err != nil {
		sCancel()
		dCtx, dCancel := context.WithTimeout(context.Background(), daemon.DefaultDialTimeout)
		_, _ = client.DetachPTY(dCtx, daemon.PTYAttachParams{ID: sessionID, ClientID: clientID})
		dCancel()
		return err
	}
	m.mu.Lock()
	prev := m.remotePTYs[sessionID]
	if m.remotePTYs == nil {
		m.remotePTYs = make(map[string]*daemonPTYAttach)
	}
	m.remotePTYs[sessionID] = &daemonPTYAttach{
		client:   client,
		clientID: clientID,
		conn:     muxConn,
		stream:   muxStream,
		cancel:   sCancel,
		batch:    batch,
	}
	m.mu.Unlock()
	if prev != nil {
		detachDaemonPTYHandle(sessionID, prev)
	}
	go func() {
		defer batch.Close()
		const refillBatch = daemon.DefaultStreamInitialCredits / 2
		pendingCredits := 0
		for fr := range muxStream.Chunks() {
			if fr.EOF {
				if deps.EventsEmit != nil {
					ev := daemon.DecodePTYExitEvent(fr.Params, sessionID)
					deps.EventsEmit("pty:exit:"+sessionID, map[string]any{"code": ev.ExitCode, "err": ev.Error})
				}
				continue
			}
			if len(fr.Params) > 0 {
				var ev daemon.PTYDataEvent
				if json.Unmarshal(fr.Params, &ev) == nil && ev.DataBase64 != "" {
					if raw, dErr := base64.StdEncoding.DecodeString(ev.DataBase64); dErr == nil {
						batch.PushBytes(raw)
					}
				}
			}
			pendingCredits++
			if pendingCredits >= refillBatch {
				gCtx, gCancel := context.WithTimeout(sCtx, daemon.DefaultDialTimeout)
				_, gErr := muxStream.GrantCredits(gCtx, pendingCredits)
				gCancel()
				if gErr == nil {
					pendingCredits = 0
				}
			}
		}
	}()
	return nil
}

func writeLocalOrDaemonPTY(m *TerminalModule, stream *pty.StreamManager, sessionID, data string) error {
	if r := m.getRemotePTY(sessionID); r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.WritePTY(ctx, sessionID, []byte(data))
	}
	return stream.Write(sessionID, data)
}

func resizeLocalOrDaemonPTY(m *TerminalModule, stream *pty.StreamManager, sessionID string, cols, rows int) error {
	if r := m.getRemotePTY(sessionID); r != nil {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.ResizePTY(ctx, sessionID, cols, rows)
	}
	return stream.Resize(sessionID, cols, rows)
}

func closeLocalOrDetachDaemonPTY(m *TerminalModule, sessionID string) {
	m.mu.Lock()
	r := m.remotePTYs[sessionID]
	delete(m.remotePTYs, sessionID)
	m.mu.Unlock()
	if r != nil {
		// Detach only so daemon-owned PTY tabs survive GUI close/reload/window swaps.
		detachDaemonPTYHandle(sessionID, r)
		return
	}
	if _, stream, _, err := m.state(); err == nil {
		stream.Close(sessionID)
	}
}

func killLocalOrDaemonPTY(m *TerminalModule, sessionID string) error {
	_, stream, deps, err := m.state()
	if err != nil {
		return err
	}
	m.mu.Lock()
	r := m.remotePTYs[sessionID]
	delete(m.remotePTYs, sessionID)
	m.mu.Unlock()
	if r != nil {
		detachDaemonPTYHandle(sessionID, r)
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		defer cancel()
		return r.client.KillPTY(ctx, sessionID)
	}
	if client, ok := m.resolveDaemonPTYClient(deps); ok {
		ctx, cancel := context.WithTimeout(context.Background(), daemonMutateTimeout)
		kErr := client.KillPTY(ctx, sessionID)
		cancel()
		if kErr == nil {
			return nil
		}
	}
	stream.Close(sessionID)
	return nil
}

func listDaemonPTYsForModule(m *TerminalModule) ([]daemon.PTYSessionInfo, error) {
	_, _, deps, err := m.state()
	if err != nil {
		return nil, err
	}
	client, ok := m.resolveDaemonPTYClient(deps)
	if !ok {
		return []daemon.PTYSessionInfo{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonListTimeout)
	defer cancel()
	return client.ListPTYs(ctx)
}
