package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DataPlaneStreamMonitor identifies a live Redis MONITOR stream registered in dev0d.
	DataPlaneStreamMonitor = "monitor"
	// DataPlaneStreamPubSub identifies a live Redis Pub/Sub stream registered in dev0d.
	DataPlaneStreamPubSub = "pubsub"
	// DataPlaneStreamSQL identifies a live streaming SQL query registered in dev0d.
	DataPlaneStreamSQL = "sql_stream"

	maxDataPlaneStreams = 128
	maxPoolConsumers    = 64
)

// ErrDataPlaneNotOwned is returned when data-plane mutation RPCs are invoked while daemon.ownDataPlane is disabled.
var ErrDataPlaneNotOwned = errors.New("data plane is not owned by dev0d (enable daemon.ownDataPlane)")

// DataPlaneStreamEntry tracks metadata for a live MONITOR, Pub/Sub, or SQL stream (non-secret).
type DataPlaneStreamEntry struct {
	ID             string `json:"id"`
	PoolID         string `json:"poolId"`
	ConnID         string `json:"connId"`
	Kind           string `json:"kind"` // monitor | pubsub | sql_stream
	ConsumerID     string `json:"consumerId,omitempty"`
	StartedAt      string `json:"startedAt"`
	LastActivityAt string `json:"lastActivityAt"`
	EventsSent     uint64 `json:"eventsSent"`
	BytesSent      int64  `json:"bytesSent"`
	Active         bool   `json:"active"`
}

// DataPlanePoolView extends PoolEntry with shared consumer attachments across windows, CLI, and MCP.
type DataPlanePoolView struct {
	PoolEntry
	EngineKind string   `json:"engineKind"` // sql | redis
	Consumers  []string `json:"consumers,omitempty"`
}

// DataPlaneStatus reports aggregate telemetry for DBPoolBroker v3.
type DataPlaneStatus struct {
	Owned         bool           `json:"owned"`
	ActivePools   int            `json:"activePools"`
	PinnedTxCount int            `json:"pinnedTxCount"`
	ActiveStreams int            `json:"activeStreams"`
	StreamsByKind map[string]int `json:"streamsByKind"`
	TotalQueries  uint64         `json:"totalQueries"`
	EvictedCount  uint64         `json:"evictedCount"`
}

// DataPlanePoolMeta carries non-secret metadata synchronizing DBPoolBroker with live pools.
type DataPlanePoolMeta struct {
	ID, ConnID, Driver, Label string
	ActiveConns, IdleConns    int
	MemoryBytes               int64
}

// DataPlaneSQLQueryRequest requests a unary or streaming SQL query through dev0d (no credentials on IPC).
type DataPlaneSQLQueryRequest struct {
	ConnID     string `json:"connId"`
	Database   string `json:"database,omitempty"`
	SQL        string `json:"sql"`
	SafeMode   *bool  `json:"safeMode,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	Offset     int    `json:"offset,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
	BatchSize  int    `json:"batchSize,omitempty"`
	ConsumerID string `json:"consumerId,omitempty"`
	StreamID   string `json:"streamId,omitempty"`
}

// DataPlaneSQLResultSet holds one result set from a unary SQL query.
type DataPlaneSQLResultSet struct {
	Columns   []string `json:"columns"`
	Rows      [][]any  `json:"rows"`
	RowCount  int      `json:"rowCount"`
	Truncated bool     `json:"truncated,omitempty"`
	Warning   string   `json:"warning,omitempty"`
}

// DataPlaneSQLQueryResult holds the result of a unary SQL query executed by dev0d.
type DataPlaneSQLQueryResult struct {
	PoolID       string                  `json:"poolId"`
	ConnID       string                  `json:"connId"`
	Engine       string                  `json:"engine"`
	Columns      []string                `json:"columns"`
	Rows         [][]any                 `json:"rows"`
	RowCount     int                     `json:"rowCount"`
	AffectedRows int64                   `json:"affectedRows"`
	DurationMs   int64                   `json:"durationMs"`
	Truncated    bool                    `json:"truncated,omitempty"`
	Warning      string                  `json:"warning,omitempty"`
	ResultSets   []DataPlaneSQLResultSet `json:"resultSets,omitempty"`
}

// DataPlaneSQLStreamChunk carries one credit-paced batch of SQL rows on `dataplane.sql.stream`.
type DataPlaneSQLStreamChunk struct {
	StreamID     string   `json:"streamId"`
	Columns      []string `json:"columns,omitempty"`
	Rows         [][]any  `json:"rows,omitempty"`
	RowIndex     int      `json:"rowIndex"`
	TotalRows    int      `json:"totalRows"`
	AffectedRows int64    `json:"affectedRows,omitempty"`
	DurationMs   int64    `json:"durationMs,omitempty"`
	Truncated    bool     `json:"truncated,omitempty"`
	Warning      string   `json:"warning,omitempty"`
	Done         bool     `json:"done,omitempty"`
}

// DataPlaneRedisExecRequest requests a unary Redis command executed by dev0d.
type DataPlaneRedisExecRequest struct {
	ConnID     string `json:"connId"`
	Command    string `json:"command"`
	SafeMode   *bool  `json:"safeMode,omitempty"`
	ConsumerID string `json:"consumerId,omitempty"`
}

// DataPlaneRedisExecResult holds the result of a Redis command executed by dev0d.
type DataPlaneRedisExecResult struct {
	PoolID     string `json:"poolId"`
	ConnID     string `json:"connId"`
	Output     string `json:"output"`
	DurationMs int64  `json:"durationMs"`
}

// DataPlaneRedisMonitorRequest requests a bounded, redacted Redis MONITOR stream.
type DataPlaneRedisMonitorRequest struct {
	ConnID      string `json:"connId"`
	ConsumerID  string `json:"consumerId,omitempty"`
	StreamID    string `json:"streamId,omitempty"`
	ConfirmProd bool   `json:"confirmProd,omitempty"`
}

// DataPlaneRedisPubSubRequest requests a bounded Redis Pub/Sub stream.
type DataPlaneRedisPubSubRequest struct {
	ConnID     string   `json:"connId"`
	Channels   []string `json:"channels,omitempty"`
	Patterns   []string `json:"patterns,omitempty"`
	ConsumerID string   `json:"consumerId,omitempty"`
	StreamID   string   `json:"streamId,omitempty"`
}

// DataPlaneStreamEvent carries one redacted Redis MONITOR or Pub/Sub event frame.
type DataPlaneStreamEvent struct {
	StreamID  string `json:"streamId"`
	Kind      string `json:"kind"` // monitor | message | pmessage | ready
	Line      string `json:"line,omitempty"`
	Channel   string `json:"channel,omitempty"`
	Pattern   string `json:"pattern,omitempty"`
	Payload   string `json:"payload,omitempty"`
	Dropped   int64  `json:"dropped,omitempty"`
	Timestamp string `json:"timestamp"`
}

// DataPlaneExecutor backs DataPlaneBroker with real DB/Redis pools and cancellable streams.
type DataPlaneExecutor interface {
	ExecSQL(ctx context.Context, req DataPlaneSQLQueryRequest) (DataPlaneSQLQueryResult, DataPlanePoolMeta, error)
	StreamSQL(ctx context.Context, streamID string, req DataPlaneSQLQueryRequest, send func(DataPlaneSQLStreamChunk) error) (DataPlanePoolMeta, uint64, int64, error)
	ExecRedis(ctx context.Context, req DataPlaneRedisExecRequest) (DataPlaneRedisExecResult, DataPlanePoolMeta, error)
	StreamRedisMonitor(ctx context.Context, streamID string, req DataPlaneRedisMonitorRequest, send func(DataPlaneStreamEvent) error) (DataPlanePoolMeta, uint64, int64, error)
	StreamRedisPubSub(ctx context.Context, streamID string, req DataPlaneRedisPubSubRequest, send func(DataPlaneStreamEvent) error) (DataPlanePoolMeta, uint64, int64, error)
	EvictPool(poolID, connID, engineKind string)
	CancelStream(streamID string)
}

// DataPlaneBroker wraps DBPoolBroker with opt-in dev0d-hosted warm pool sharing,
// live stream registrations, and optional execution hooks.
type DataPlaneBroker struct {
	broker         *DBPoolBroker
	owned          atomic.Bool
	mu             sync.RWMutex
	consumers      map[string]map[string]struct{}
	streams        map[string]DataPlaneStreamEntry
	streamCancels  map[string]context.CancelFunc
	executor       DataPlaneExecutor
	onCancelStream func(streamID string)
}

// NewDataPlaneBroker constructs a DBPoolBroker v3 controller wrapping broker.
func NewDataPlaneBroker(broker *DBPoolBroker, ownDataPlane bool) *DataPlaneBroker {
	if broker == nil {
		broker = NewDBPoolBroker()
	}
	dp := &DataPlaneBroker{
		broker:        broker,
		consumers:     make(map[string]map[string]struct{}),
		streams:       make(map[string]DataPlaneStreamEntry),
		streamCancels: make(map[string]context.CancelFunc),
	}
	dp.owned.Store(ownDataPlane)
	return dp
}

// Broker returns the underlying DBPoolBroker v2 instance.
func (d *DataPlaneBroker) Broker() *DBPoolBroker { return d.broker }

// IsOwned reports whether dev0d currently owns the shared data plane.
func (d *DataPlaneBroker) IsOwned() bool { return d != nil && d.owned.Load() }

// SetOwned updates ownership live (used by daemon.config.reload without restarting dev0d).
func (d *DataPlaneBroker) SetOwned(own bool) {
	if d != nil {
		d.owned.Store(own)
	}
}

// SetExecutor attaches a live DB/Redis execution backend to d.
func (d *DataPlaneBroker) SetExecutor(exec DataPlaneExecutor) {
	if d != nil {
		d.mu.Lock()
		d.executor = exec
		d.mu.Unlock()
	}
}

// Executor returns the currently attached DataPlaneExecutor (or nil).
func (d *DataPlaneBroker) Executor() DataPlaneExecutor {
	if d == nil {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.executor
}

// SetOnCancelStream registers an optional callback invoked when a registered stream is removed.
func (d *DataPlaneBroker) SetOnCancelStream(fn func(streamID string)) {
	d.mu.Lock()
	d.onCancelStream = fn
	d.mu.Unlock()
}

func (d *DataPlaneBroker) requireExecutor() (DataPlaneExecutor, error) {
	if !d.IsOwned() {
		return nil, ErrDataPlaneNotOwned
	}
	if exec := d.Executor(); exec != nil {
		return exec, nil
	}
	return nil, errors.New("data plane executor unavailable")
}

func (d *DataPlaneBroker) recordPoolActivity(meta DataPlanePoolMeta, deltaQueries uint64) {
	if strings.TrimSpace(meta.ID) == "" {
		return
	}
	if !d.hasPool(meta.ID) {
		_ = d.broker.Upsert(PoolEntry{ID: meta.ID, ConnID: meta.ConnID, Driver: meta.Driver, Label: meta.Label, ActiveConns: meta.ActiveConns, IdleConns: meta.IdleConns, MemoryBytes: meta.MemoryBytes})
	}
	if deltaQueries > 0 || meta.ActiveConns > 0 || meta.IdleConns > 0 || meta.MemoryBytes > 0 {
		_, _ = d.broker.RecordTelemetry(meta.ID, deltaQueries, meta.ActiveConns, meta.IdleConns, meta.MemoryBytes)
	}
}

func (d *DataPlaneBroker) hasPool(id string) bool {
	for _, p := range d.broker.List() {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (d *DataPlaneBroker) bindStreamCancel(id string, cancel context.CancelFunc) {
	d.mu.Lock()
	if prev := d.streamCancels[id]; prev != nil {
		prev()
	}
	d.streamCancels[id] = cancel
	d.mu.Unlock()
}

func (d *DataPlaneBroker) clearStreamCancel(id string) {
	d.mu.Lock()
	delete(d.streamCancels, id)
	d.mu.Unlock()
}

func (d *DataPlaneBroker) cancelMatchingStreams(match func(DataPlaneStreamEntry) bool, extraLocked func()) int {
	var ids []string
	var cancels []context.CancelFunc
	d.mu.Lock()
	if extraLocked != nil {
		extraLocked()
	}
	for sid, st := range d.streams {
		if !match(st) {
			continue
		}
		delete(d.streams, sid)
		ids = append(ids, sid)
		if fn := d.streamCancels[sid]; fn != nil {
			cancels = append(cancels, fn)
		}
		delete(d.streamCancels, sid)
	}
	cb := d.onCancelStream
	d.mu.Unlock()
	for _, fn := range cancels {
		fn()
	}
	for _, sid := range ids {
		if cb != nil {
			cb(sid)
		}
	}
	return len(ids)
}

func isValidDataPlaneStreamKind(k string) bool {
	return k == DataPlaneStreamMonitor || k == DataPlaneStreamPubSub || k == DataPlaneStreamSQL
}

func deriveEngineKind(driver string) string {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "redis", "rediss", "redis-cluster", "redis-sentinel":
		return "redis"
	default:
		return "sql"
	}
}

// AttachConsumer attaches a window, CLI, or MCP consumer ID to a warm pool.
func (d *DataPlaneBroker) AttachConsumer(poolID, consumerID string) (DataPlanePoolView, error) {
	if !d.IsOwned() {
		return DataPlanePoolView{}, ErrDataPlaneNotOwned
	}
	pid, cid := strings.TrimSpace(poolID), strings.TrimSpace(consumerID)
	if pid == "" || hasControlChars(pid) {
		return DataPlanePoolView{}, errors.New("invalid poolId")
	}
	if cid == "" || hasControlChars(cid) {
		return DataPlanePoolView{}, errors.New("invalid consumerId")
	}
	var matched *PoolEntry
	for _, p := range d.broker.List() {
		if p.ID == pid {
			cp := p
			matched = &cp
			break
		}
	}
	if matched == nil {
		return DataPlanePoolView{}, fmt.Errorf("db pool %q not found", pid)
	}
	d.mu.Lock()
	set := d.consumers[pid]
	if set == nil {
		set = make(map[string]struct{})
		d.consumers[pid] = set
	}
	if _, exists := set[cid]; !exists && len(set) >= maxPoolConsumers {
		d.mu.Unlock()
		return DataPlanePoolView{}, fmt.Errorf("pool %q consumer limit (%d) reached", pid, maxPoolConsumers)
	}
	set[cid] = struct{}{}
	consumers := sortedKeys(set)
	d.mu.Unlock()
	return DataPlanePoolView{PoolEntry: *matched, EngineKind: deriveEngineKind(matched.Driver), Consumers: consumers}, nil
}

// DetachConsumer detaches a consumer ID from poolID while keeping the warm pool alive.
func (d *DataPlaneBroker) DetachConsumer(poolID, consumerID string) ([]string, error) {
	pid, cid := strings.TrimSpace(poolID), strings.TrimSpace(consumerID)
	if pid == "" || cid == "" {
		return nil, errors.New("poolId and consumerId are required")
	}
	d.mu.Lock()
	if set, ok := d.consumers[pid]; ok {
		delete(set, cid)
		if len(set) == 0 {
			delete(d.consumers, pid)
		}
	}
	consumers := sortedKeys(d.consumers[pid])
	d.mu.Unlock()
	return consumers, nil
}

// DetachConsumerEverywhere removes consumerID from all pools and cancels only its streams.
func (d *DataPlaneBroker) DetachConsumerEverywhere(consumerID string) int {
	cid := strings.TrimSpace(consumerID)
	if cid == "" {
		return 0
	}
	return d.cancelMatchingStreams(func(st DataPlaneStreamEntry) bool { return st.ConsumerID == cid }, func() {
		for pid, set := range d.consumers {
			delete(set, cid)
			if len(set) == 0 {
				delete(d.consumers, pid)
			}
		}
	})
}

// CancelPoolStreams cancels and removes all active streams bound to poolID.
func (d *DataPlaneBroker) CancelPoolStreams(poolID string) int {
	pid := strings.TrimSpace(poolID)
	if pid == "" {
		return 0
	}
	return d.cancelMatchingStreams(func(st DataPlaneStreamEntry) bool { return st.PoolID == pid }, nil)
}

// CloseAllStreams cancels and clears every active data-plane stream cleanly on shutdown.
func (d *DataPlaneBroker) CloseAllStreams() {
	if d == nil {
		return
	}
	_ = d.cancelMatchingStreams(func(DataPlaneStreamEntry) bool { return true }, func() {
		for sid, fn := range d.streamCancels {
			if _, ok := d.streams[sid]; !ok && fn != nil {
				fn()
				delete(d.streamCancels, sid)
			}
		}
	})
}

// EvictPool evicts a pool from DBPoolBroker, cancels its active streams, and closes live handles.
func (d *DataPlaneBroker) EvictPool(poolID string, force bool) (bool, error) {
	if !d.IsOwned() {
		return false, ErrDataPlaneNotOwned
	}
	pid := strings.TrimSpace(poolID)
	if pid == "" || hasControlChars(pid) {
		return false, errors.New("invalid poolId")
	}
	var connID, engineKind string
	for _, p := range d.broker.List() {
		if p.ID == pid {
			connID, engineKind = p.ConnID, deriveEngineKind(p.Driver)
			break
		}
	}
	evicted, err := d.broker.EvictV2(pid, force)
	if err != nil {
		return false, err
	}
	if evicted {
		d.mu.Lock()
		delete(d.consumers, pid)
		exec := d.executor
		d.mu.Unlock()
		d.CancelPoolStreams(pid)
		if exec != nil {
			exec.EvictPool(pid, connID, engineKind)
		}
	}
	return evicted, nil
}

// ListPools returns all warm pools annotated with engineKind and attached consumers.
func (d *DataPlaneBroker) ListPools() []DataPlanePoolView {
	pools := d.broker.List()
	d.mu.RLock()
	out := make([]DataPlanePoolView, 0, len(pools))
	for _, p := range pools {
		out = append(out, DataPlanePoolView{PoolEntry: p, EngineKind: deriveEngineKind(p.Driver), Consumers: sortedKeys(d.consumers[p.ID])})
	}
	d.mu.RUnlock()
	return out
}

// RegisterStream records a live MONITOR, Pub/Sub, or SQL query stream in the shared data plane.
func (d *DataPlaneBroker) RegisterStream(entry DataPlaneStreamEntry) (DataPlaneStreamEntry, error) {
	if !d.IsOwned() {
		return DataPlaneStreamEntry{}, ErrDataPlaneNotOwned
	}
	id, poolID, kind := strings.TrimSpace(entry.ID), strings.TrimSpace(entry.PoolID), strings.ToLower(strings.TrimSpace(entry.Kind))
	if id == "" || hasControlChars(id) || poolID == "" || hasControlChars(poolID) {
		return DataPlaneStreamEntry{}, errors.New("invalid stream id or poolId")
	}
	if !isValidDataPlaneStreamKind(kind) {
		return DataPlaneStreamEntry{}, fmt.Errorf("invalid data plane stream kind %q (want monitor|pubsub|sql_stream)", entry.Kind)
	}
	if hasControlChars(entry.ConnID) || hasControlChars(entry.ConsumerID) {
		return DataPlaneStreamEntry{}, errors.New("control characters not allowed in stream metadata")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	entry.ID, entry.PoolID, entry.Kind = id, poolID, kind
	entry.ConnID, entry.ConsumerID = strings.TrimSpace(entry.ConnID), strings.TrimSpace(entry.ConsumerID)
	if entry.StartedAt == "" {
		entry.StartedAt = now
	}
	entry.LastActivityAt, entry.Active = now, true
	d.mu.Lock()
	if _, exists := d.streams[id]; !exists && len(d.streams) >= maxDataPlaneStreams {
		d.mu.Unlock()
		return DataPlaneStreamEntry{}, fmt.Errorf("data plane stream registry full (max %d)", maxDataPlaneStreams)
	}
	d.streams[id] = entry
	d.mu.Unlock()
	return entry, nil
}

// HeartbeatStream updates live stream counters without leaking payloads or secrets.
func (d *DataPlaneBroker) HeartbeatStream(streamID string, deltaEvents uint64, deltaBytes int64) (DataPlaneStreamEntry, error) {
	id := strings.TrimSpace(streamID)
	d.mu.Lock()
	entry, ok := d.streams[id]
	if !ok {
		d.mu.Unlock()
		return DataPlaneStreamEntry{}, fmt.Errorf("data plane stream %q not found", id)
	}
	entry.EventsSent += deltaEvents
	if deltaBytes > 0 {
		entry.BytesSent += deltaBytes
	}
	entry.LastActivityAt = time.Now().UTC().Format(time.RFC3339Nano)
	d.streams[id] = entry
	d.mu.Unlock()
	return entry, nil
}

// UnregisterStream removes a registered live stream, cancels its ctx, and fires onCancelStream outside the lock.
func (d *DataPlaneBroker) UnregisterStream(streamID string) bool {
	id := strings.TrimSpace(streamID)
	d.mu.Lock()
	_, ok := d.streams[id]
	delete(d.streams, id)
	cancelFn, hasCancel := d.streamCancels[id]
	delete(d.streamCancels, id)
	cb := d.onCancelStream
	d.mu.Unlock()
	if hasCancel && cancelFn != nil {
		cancelFn()
	}
	if (ok || hasCancel) && cb != nil {
		cb(id)
	}
	return ok || hasCancel
}

// ListStreams returns a deterministic snapshot of active streams sorted by ID.
func (d *DataPlaneBroker) ListStreams(kindFilter string) []DataPlaneStreamEntry {
	filter := strings.ToLower(strings.TrimSpace(kindFilter))
	d.mu.RLock()
	out := make([]DataPlaneStreamEntry, 0, len(d.streams))
	for _, st := range d.streams {
		if filter == "" || st.Kind == filter {
			out = append(out, st)
		}
	}
	d.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Status builds an aggregate snapshot of DBPoolBroker v3.
func (d *DataPlaneBroker) Status() DataPlaneStatus {
	stats := d.broker.Stats()
	byKind := map[string]int{DataPlaneStreamMonitor: 0, DataPlaneStreamPubSub: 0, DataPlaneStreamSQL: 0}
	d.mu.RLock()
	for _, st := range d.streams {
		byKind[st.Kind]++
	}
	activeStreams := len(d.streams)
	d.mu.RUnlock()
	return DataPlaneStatus{Owned: d.IsOwned(), ActivePools: stats.TotalPools, PinnedTxCount: stats.TotalPinnedTx, ActiveStreams: activeStreams, StreamsByKind: byKind, TotalQueries: stats.TotalQueries, EvictedCount: stats.EvictedCount}
}

func sortedKeys(set map[string]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func decodeDP[T any](p json.RawMessage, method string) (T, error) {
	var v T
	if len(p) == 0 || json.Unmarshal(p, &v) != nil {
		return v, fmt.Errorf("invalid %s params", method)
	}
	return v, nil
}

func registerDPUnary[Req any](s *Server, method string, fn func(context.Context, Req) (any, error)) error {
	return s.Register(method, func(ctx context.Context, p json.RawMessage) (any, error) {
		req, err := decodeDP[Req](p, method)
		if err != nil {
			return nil, err
		}
		return fn(ctx, req)
	})
}

// RegisterDBPoolBrokerV3Handlers registers DBPoolBroker v3 shared data-plane RPC and stream handlers on s.
func RegisterDBPoolBrokerV3Handlers(s *Server, dp *DataPlaneBroker) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if dp == nil {
		return nil
	}
	return errors.Join(
		s.Register("dataplane.status", func(_ context.Context, _ json.RawMessage) (any, error) { return dp.Status(), nil }),
		s.Register("dataplane.pool.list", func(_ context.Context, _ json.RawMessage) (any, error) { return dp.ListPools(), nil }),
		registerDPUnary(s, "dataplane.pool.attach", func(_ context.Context, r struct{ PoolID, ConsumerID string }) (any, error) {
			v, err := dp.AttachConsumer(r.PoolID, r.ConsumerID)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.attached", map[string]any{"poolId": v.ID, "consumerId": strings.TrimSpace(r.ConsumerID), "consumers": v.Consumers})
			}
			return v, err
		}),
		registerDPUnary(s, "dataplane.pool.detach", func(_ context.Context, r struct{ PoolID, ConsumerID string }) (any, error) {
			cs, err := dp.DetachConsumer(r.PoolID, r.ConsumerID)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.detached", map[string]any{"poolId": strings.TrimSpace(r.PoolID), "consumerId": strings.TrimSpace(r.ConsumerID), "consumers": cs})
			}
			return map[string]any{"poolId": strings.TrimSpace(r.PoolID), "consumers": cs}, err
		}),
		registerDPUnary(s, "dataplane.pool.evict", func(_ context.Context, r struct {
			PoolID string `json:"poolId"`
			Force  bool   `json:"force,omitempty"`
		}) (any, error) {
			if strings.TrimSpace(r.PoolID) == "" {
				return nil, errors.New("poolId is required")
			}
			ev, err := dp.EvictPool(r.PoolID, r.Force)
			return map[string]any{"poolId": strings.TrimSpace(r.PoolID), "evicted": ev, "forced": r.Force}, err
		}),
		registerDPUnary(s, "dataplane.stream.register", func(_ context.Context, e DataPlaneStreamEntry) (any, error) {
			saved, err := dp.RegisterStream(e)
			if err == nil {
				_ = s.Publish("db.pool.dataplane.stream_started", saved)
			}
			return saved, err
		}),
		registerDPUnary(s, "dataplane.stream.heartbeat", func(_ context.Context, r struct {
			StreamID    string `json:"streamId"`
			DeltaEvents uint64 `json:"deltaEvents,omitempty"`
			DeltaBytes  int64  `json:"deltaBytes,omitempty"`
		}) (any, error) {
			if strings.TrimSpace(r.StreamID) == "" {
				return nil, errors.New("streamId is required")
			}
			return dp.HeartbeatStream(r.StreamID, r.DeltaEvents, r.DeltaBytes)
		}),
		s.Register("dataplane.stream.unregister", func(_ context.Context, p json.RawMessage) (any, error) { return unregisterStreamRPC(s, dp, p) }),
		s.Register("dataplane.stream.cancel", func(_ context.Context, p json.RawMessage) (any, error) { return unregisterStreamRPC(s, dp, p) }),
		s.Register("dataplane.stream.list", func(_ context.Context, p json.RawMessage) (any, error) {
			var req struct{ Kind string }
			if len(p) > 0 && json.Unmarshal(p, &req) != nil {
				return nil, errors.New("invalid dataplane.stream.list params")
			}
			return dp.ListStreams(req.Kind), nil
		}),
		registerDPUnary(s, "dataplane.sql.query", func(ctx context.Context, r DataPlaneSQLQueryRequest) (any, error) {
			exec, err := dp.requireExecutor()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(r.ConnID) == "" || strings.TrimSpace(r.SQL) == "" {
				return nil, errors.New("connId and sql are required")
			}
			res, meta, err := exec.ExecSQL(ctx, r)
			dp.recordPoolActivity(meta, 1)
			return res, err
		}),
		registerDPUnary(s, "dataplane.redis.exec", func(ctx context.Context, r DataPlaneRedisExecRequest) (any, error) {
			exec, err := dp.requireExecutor()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(r.ConnID) == "" || strings.TrimSpace(r.Command) == "" {
				return nil, errors.New("connId and command are required")
			}
			res, meta, err := exec.ExecRedis(ctx, r)
			dp.recordPoolActivity(meta, 1)
			return res, err
		}),
		registerDPStream(s, dp, "dataplane.sql.stream", DataPlaneStreamSQL,
			func(r *DataPlaneSQLQueryRequest) (string, string, string, error) {
				if strings.TrimSpace(r.SQL) == "" {
					return "", "", "", errors.New("connId and sql are required")
				}
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneSQLQueryRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamSQL(ctx, id, r, func(ch DataPlaneSQLStreamChunk) error { return send(ch, false) })
			}),
		registerDPStream(s, dp, "dataplane.redis.monitor", DataPlaneStreamMonitor,
			func(r *DataPlaneRedisMonitorRequest) (string, string, string, error) {
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneRedisMonitorRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamRedisMonitor(ctx, id, r, func(ev DataPlaneStreamEvent) error { return send(ev, false) })
			}),
		registerDPStream(s, dp, "dataplane.redis.pubsub", DataPlaneStreamPubSub,
			func(r *DataPlaneRedisPubSubRequest) (string, string, string, error) {
				return r.StreamID, r.ConnID, r.ConsumerID, nil
			},
			func(ctx context.Context, e DataPlaneExecutor, id string, r DataPlaneRedisPubSubRequest, send func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error) {
				return e.StreamRedisPubSub(ctx, id, r, func(ev DataPlaneStreamEvent) error { return send(ev, false) })
			}),
	)
}

func unregisterStreamRPC(s *Server, dp *DataPlaneBroker, p json.RawMessage) (any, error) {
	req, err := decodeDP[struct {
		StreamID string `json:"streamId"`
	}](p, "dataplane.stream.unregister")
	if err != nil || strings.TrimSpace(req.StreamID) == "" {
		return nil, errors.New("streamId is required")
	}
	id := strings.TrimSpace(req.StreamID)
	removed := dp.UnregisterStream(id)
	if removed {
		_ = s.Publish("db.pool.dataplane.stream_stopped", map[string]string{"streamId": id})
	}
	return map[string]any{"streamId": id, "removed": removed}, nil
}

func registerDPStream[Req any](s *Server, dp *DataPlaneBroker, method, kind string,
	metaOf func(*Req) (string, string, string, error),
	run func(context.Context, DataPlaneExecutor, string, Req, func(any, bool) error) (DataPlanePoolMeta, uint64, int64, error),
) error {
	return s.RegisterStream(method, func(ctx context.Context, p json.RawMessage, send func(any, bool) error) error {
		exec, err := dp.requireExecutor()
		if err != nil {
			return err
		}
		req, err := decodeDP[Req](p, method)
		if err != nil {
			return err
		}
		streamID, connID, consumerID, err := metaOf(&req)
		if err != nil {
			return err
		}
		cid := strings.TrimSpace(connID)
		if cid == "" || hasControlChars(cid) {
			return errors.New("invalid connId")
		}
		id := strings.TrimSpace(streamID)
		if id == "" {
			id = fmt.Sprintf("dp-%s-%d", kind, s.streamSeq.Add(1))
		}
		if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: id, PoolID: cid, ConnID: cid, Kind: kind, ConsumerID: consumerID}); err != nil {
			return err
		}
		sCtx, cancel := context.WithCancel(ctx)
		dp.bindStreamCancel(id, cancel)
		defer func() {
			cancel()
			dp.clearStreamCancel(id)
			if dp.UnregisterStream(id) {
				_ = s.Publish("db.pool.dataplane.stream_stopped", map[string]string{"streamId": id})
			}
		}()
		_ = s.Publish("db.pool.dataplane.stream_started", DataPlaneStreamEntry{ID: id, PoolID: cid, ConnID: cid, Kind: kind, ConsumerID: consumerID, Active: true})
		meta, events, nbytes, err := run(sCtx, exec, id, req, send)
		if meta.ID != "" {
			dp.recordPoolActivity(meta, 1)
		}
		if events > 0 || nbytes > 0 {
			_, _ = dp.HeartbeatStream(id, events, nbytes)
		}
		return err
	})
}
