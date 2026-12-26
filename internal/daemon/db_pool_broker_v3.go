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

// ErrDataPlaneNotOwned is returned when data-plane mutation RPCs are invoked while
// daemon.ownDataPlane is disabled.
var ErrDataPlaneNotOwned = errors.New("data plane is not owned by dev0d (enable daemon.ownDataPlane)")

// DataPlaneStreamEntry tracks metadata for a live MONITOR, Pub/Sub, or SQL query stream
// hosted by dev0d's shared data plane (strictly non-secret metadata).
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

// DataPlanePoolView extends PoolEntry with shared consumer attachments across GUI windows, CLI, and MCP.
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

// DataPlaneBroker wraps DBPoolBroker with opt-in dev0d-hosted warm pool sharing across
// multi-window GUI, --cli, and MCP, plus live stream registrations (MONITOR, Pub/Sub, SQL streams).
//
// INTEGRATOR SEAM (config.v8): construct with cfg.Daemon.OwnDataPlane once internal/config
// adds OwnDataPlane bool to DaemonConfig.
type DataPlaneBroker struct {
	broker         *DBPoolBroker
	owned          atomic.Bool
	mu             sync.RWMutex
	consumers      map[string]map[string]struct{} // poolID -> consumerIDs (window/cli/mcp)
	streams        map[string]DataPlaneStreamEntry
	onCancelStream func(streamID string)
}

// NewDataPlaneBroker constructs a DBPoolBroker v3 controller wrapping broker.
func NewDataPlaneBroker(broker *DBPoolBroker, ownDataPlane bool) *DataPlaneBroker {
	if broker == nil {
		broker = NewDBPoolBroker()
	}
	dp := &DataPlaneBroker{
		broker:    broker,
		consumers: make(map[string]map[string]struct{}),
		streams:   make(map[string]DataPlaneStreamEntry),
	}
	dp.owned.Store(ownDataPlane)
	return dp
}

// Broker returns the underlying DBPoolBroker v2 instance.
func (d *DataPlaneBroker) Broker() *DBPoolBroker { return d.broker }

// IsOwned reports whether dev0d currently owns the shared data plane.
func (d *DataPlaneBroker) IsOwned() bool {
	if d == nil {
		return false
	}
	return d.owned.Load()
}

// SetOwned updates ownership live (used by daemon.config.reload without restarting dev0d).
func (d *DataPlaneBroker) SetOwned(own bool) {
	if d == nil {
		return
	}
	d.owned.Store(own)
}

// SetOnCancelStream registers an optional callback invoked when a registered stream is removed.
func (d *DataPlaneBroker) SetOnCancelStream(fn func(streamID string)) {
	d.mu.Lock()
	d.onCancelStream = fn
	d.mu.Unlock()
}

func isValidDataPlaneStreamKind(kind string) bool {
	switch kind {
	case DataPlaneStreamMonitor, DataPlaneStreamPubSub, DataPlaneStreamSQL:
		return true
	default:
		return false
	}
}

func deriveEngineKind(driver string) string {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "redis", "rediss", "redis-cluster", "redis-sentinel":
		return "redis"
	default:
		return "sql"
	}
}

// AttachConsumer attaches a window, CLI, or MCP consumer ID to a warm pool so it stays tracked
// independently of any single GUI window lifetime.
func (d *DataPlaneBroker) AttachConsumer(poolID, consumerID string) (DataPlanePoolView, error) {
	if !d.IsOwned() {
		return DataPlanePoolView{}, ErrDataPlaneNotOwned
	}
	pid := strings.TrimSpace(poolID)
	cid := strings.TrimSpace(consumerID)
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

	return DataPlanePoolView{
		PoolEntry:  *matched,
		EngineKind: deriveEngineKind(matched.Driver),
		Consumers:  consumers,
	}, nil
}

// DetachConsumer detaches a consumer ID from poolID. The warm pool itself stays alive so
// multi-window GUI, CLI, and MCP continue sharing it and survive GUI restarts.
func (d *DataPlaneBroker) DetachConsumer(poolID, consumerID string) ([]string, error) {
	pid := strings.TrimSpace(poolID)
	cid := strings.TrimSpace(consumerID)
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

// DetachConsumerEverywhere removes consumerID from all pools and cancels only streams
// owned by that consumer (never evicting warm pools or pinned transactions).
func (d *DataPlaneBroker) DetachConsumerEverywhere(consumerID string) int {
	cid := strings.TrimSpace(consumerID)
	if cid == "" {
		return 0
	}
	var cancelIDs []string
	var cb func(string)
	d.mu.Lock()
	for pid, set := range d.consumers {
		delete(set, cid)
		if len(set) == 0 {
			delete(d.consumers, pid)
		}
	}
	for sid, st := range d.streams {
		if st.ConsumerID == cid {
			delete(d.streams, sid)
			cancelIDs = append(cancelIDs, sid)
		}
	}
	cb = d.onCancelStream
	d.mu.Unlock()
	if cb != nil {
		for _, sid := range cancelIDs {
			cb(sid)
		}
	}
	return len(cancelIDs)
}

// ListPools returns all warm pools annotated with engineKind and attached consumers.
func (d *DataPlaneBroker) ListPools() []DataPlanePoolView {
	pools := d.broker.List()
	d.mu.RLock()
	out := make([]DataPlanePoolView, 0, len(pools))
	for _, p := range pools {
		out = append(out, DataPlanePoolView{
			PoolEntry:  p,
			EngineKind: deriveEngineKind(p.Driver),
			Consumers:  sortedKeys(d.consumers[p.ID]),
		})
	}
	d.mu.RUnlock()
	return out
}

// RegisterStream records a live MONITOR, Pub/Sub, or SQL query stream in the shared data plane.
func (d *DataPlaneBroker) RegisterStream(entry DataPlaneStreamEntry) (DataPlaneStreamEntry, error) {
	if !d.IsOwned() {
		return DataPlaneStreamEntry{}, ErrDataPlaneNotOwned
	}
	id := strings.TrimSpace(entry.ID)
	if id == "" || hasControlChars(id) {
		return DataPlaneStreamEntry{}, errors.New("invalid stream id")
	}
	kind := strings.ToLower(strings.TrimSpace(entry.Kind))
	if !isValidDataPlaneStreamKind(kind) {
		return DataPlaneStreamEntry{}, fmt.Errorf("invalid data plane stream kind %q (want monitor|pubsub|sql_stream)", entry.Kind)
	}
	poolID := strings.TrimSpace(entry.PoolID)
	if poolID == "" || hasControlChars(poolID) {
		return DataPlaneStreamEntry{}, errors.New("invalid poolId")
	}
	if hasControlChars(entry.ConnID) || hasControlChars(entry.ConsumerID) {
		return DataPlaneStreamEntry{}, errors.New("control characters not allowed in stream metadata")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	entry.ID = id
	entry.PoolID = poolID
	entry.ConnID = strings.TrimSpace(entry.ConnID)
	entry.Kind = kind
	entry.ConsumerID = strings.TrimSpace(entry.ConsumerID)
	if entry.StartedAt == "" {
		entry.StartedAt = now
	}
	entry.LastActivityAt = now
	entry.Active = true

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

// UnregisterStream removes a registered live stream and fires onCancelStream outside the lock.
func (d *DataPlaneBroker) UnregisterStream(streamID string) bool {
	id := strings.TrimSpace(streamID)
	d.mu.Lock()
	_, ok := d.streams[id]
	if ok {
		delete(d.streams, id)
	}
	cb := d.onCancelStream
	d.mu.Unlock()
	if ok && cb != nil {
		cb(id)
	}
	return ok
}

// ListStreams returns a deterministic snapshot of active streams sorted by ID.
func (d *DataPlaneBroker) ListStreams(kindFilter string) []DataPlaneStreamEntry {
	filter := strings.ToLower(strings.TrimSpace(kindFilter))
	d.mu.RLock()
	out := make([]DataPlaneStreamEntry, 0, len(d.streams))
	for _, st := range d.streams {
		if filter != "" && st.Kind != filter {
			continue
		}
		out = append(out, st)
	}
	d.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Status builds an aggregate snapshot of DBPoolBroker v3.
func (d *DataPlaneBroker) Status() DataPlaneStatus {
	stats := d.broker.Stats()
	byKind := map[string]int{
		DataPlaneStreamMonitor: 0,
		DataPlaneStreamPubSub:  0,
		DataPlaneStreamSQL:     0,
	}
	d.mu.RLock()
	for _, st := range d.streams {
		byKind[st.Kind]++
	}
	activeStreams := len(d.streams)
	d.mu.RUnlock()
	return DataPlaneStatus{
		Owned:         d.IsOwned(),
		ActivePools:   stats.TotalPools,
		PinnedTxCount: stats.TotalPinnedTx,
		ActiveStreams: activeStreams,
		StreamsByKind: byKind,
		TotalQueries:  stats.TotalQueries,
		EvictedCount:  stats.EvictedCount,
	}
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

// RegisterDBPoolBrokerV3Handlers registers DBPoolBroker v3 shared data-plane RPC handlers on s.
func RegisterDBPoolBrokerV3Handlers(s *Server, dp *DataPlaneBroker) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if dp == nil {
		return nil
	}
	if err := s.Register("dataplane.status", func(_ context.Context, _ json.RawMessage) (any, error) {
		return dp.Status(), nil
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.pool.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		return dp.ListPools(), nil
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.pool.attach", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID     string `json:"poolId"`
			ConsumerID string `json:"consumerId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid dataplane.pool.attach params")
		}
		view, err := dp.AttachConsumer(req.PoolID, req.ConsumerID)
		if err != nil {
			return nil, err
		}
		_ = s.Publish("db.pool.dataplane.attached", map[string]any{"poolId": view.ID, "consumerId": strings.TrimSpace(req.ConsumerID), "consumers": view.Consumers})
		return view, nil
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.pool.detach", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID     string `json:"poolId"`
			ConsumerID string `json:"consumerId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid dataplane.pool.detach params")
		}
		consumers, err := dp.DetachConsumer(req.PoolID, req.ConsumerID)
		if err != nil {
			return nil, err
		}
		_ = s.Publish("db.pool.dataplane.detached", map[string]any{"poolId": strings.TrimSpace(req.PoolID), "consumerId": strings.TrimSpace(req.ConsumerID), "consumers": consumers})
		return map[string]any{"poolId": strings.TrimSpace(req.PoolID), "consumers": consumers}, nil
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.stream.register", func(_ context.Context, params json.RawMessage) (any, error) {
		var entry DataPlaneStreamEntry
		if len(params) == 0 || json.Unmarshal(params, &entry) != nil {
			return nil, errors.New("invalid dataplane.stream.register params")
		}
		saved, err := dp.RegisterStream(entry)
		if err != nil {
			return nil, err
		}
		_ = s.Publish("db.pool.dataplane.stream_started", saved)
		return saved, nil
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.stream.heartbeat", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			StreamID    string `json:"streamId"`
			DeltaEvents uint64 `json:"deltaEvents,omitempty"`
			DeltaBytes  int64  `json:"deltaBytes,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.StreamID) == "" {
			return nil, errors.New("streamId is required")
		}
		return dp.HeartbeatStream(req.StreamID, req.DeltaEvents, req.DeltaBytes)
	}); err != nil {
		return err
	}
	if err := s.Register("dataplane.stream.unregister", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			StreamID string `json:"streamId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.StreamID) == "" {
			return nil, errors.New("streamId is required")
		}
		removed := dp.UnregisterStream(req.StreamID)
		if removed {
			_ = s.Publish("db.pool.dataplane.stream_stopped", map[string]string{"streamId": strings.TrimSpace(req.StreamID)})
		}
		return map[string]any{"streamId": strings.TrimSpace(req.StreamID), "removed": removed}, nil
	}); err != nil {
		return err
	}
	return s.Register("dataplane.stream.list", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			Kind string `json:"kind,omitempty"`
		}
		if len(params) > 0 {
			if err := json.Unmarshal(params, &req); err != nil {
				return nil, errors.New("invalid dataplane.stream.list params")
			}
		}
		return dp.ListStreams(req.Kind), nil
	})
}
