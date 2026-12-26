package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

func derivePoolState(entry PoolEntry) string {
	if entry.PinnedTxCount > 0 {
		return "pinned"
	}
	if entry.ActiveConns > 0 {
		return "active"
	}
	return "idle"
}

func (b *DBPoolBroker) pinnedCountLocked(id string, entry PoolEntry) int {
	if n := len(b.pins[id]); n > 0 {
		return n
	}
	return entry.PinnedTxCount
}

// PinTx attaches a live transaction handle pin to poolID, protecting the pool from silent eviction.
func (b *DBPoolBroker) PinTx(poolID, txID string) (PoolEntry, error) {
	pid := strings.TrimSpace(poolID)
	tid := strings.TrimSpace(txID)
	if pid == "" || hasControlChars(pid) {
		return PoolEntry{}, errors.New("invalid pool id")
	}
	if tid == "" || hasControlChars(tid) {
		return PoolEntry{}, errors.New("invalid tx id")
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.pools[pid]
	if !ok {
		return PoolEntry{}, fmt.Errorf("db pool %q not found", pid)
	}
	if b.pins == nil {
		b.pins = make(map[string]map[string]struct{})
	}
	if b.pins[pid] == nil {
		b.pins[pid] = make(map[string]struct{})
	}
	b.pins[pid][tid] = struct{}{}
	entry.PinnedTxCount = len(b.pins[pid])
	entry.LastUsedAt = time.Now().UTC()
	entry.State = derivePoolState(entry)
	b.pools[pid] = entry
	return entry, nil
}

// UnpinTx releases a pinned transaction handle from poolID.
func (b *DBPoolBroker) UnpinTx(poolID, txID string) (PoolEntry, error) {
	pid := strings.TrimSpace(poolID)
	tid := strings.TrimSpace(txID)
	if pid == "" || tid == "" {
		return PoolEntry{}, errors.New("poolId and txId are required")
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.pools[pid]
	if !ok {
		return PoolEntry{}, fmt.Errorf("db pool %q not found", pid)
	}
	if set, exists := b.pins[pid]; exists {
		delete(set, tid)
		if len(set) == 0 {
			delete(b.pins, pid)
		}
		entry.PinnedTxCount = len(b.pins[pid])
	} else if entry.PinnedTxCount > 0 {
		entry.PinnedTxCount--
	}
	entry.LastUsedAt = time.Now().UTC()
	entry.State = derivePoolState(entry)
	b.pools[pid] = entry
	return entry, nil
}

// ListPinnedTx returns a sorted list of active pinned transaction IDs for poolID.
func (b *DBPoolBroker) ListPinnedTx(poolID string) []string {
	pid := strings.TrimSpace(poolID)
	b.mu.RLock()
	set := b.pins[pid]
	out := make([]string, 0, len(set))
	for tid := range set {
		out = append(out, tid)
	}
	b.mu.RUnlock()
	sort.Strings(out)
	return out
}

// EvictV2 removes poolID from the broker and invokes onEvict. When force is false,
// pools with active pinned transactions are protected and ErrPoolPinned is returned.
func (b *DBPoolBroker) EvictV2(poolID string, force bool) (bool, error) {
	id := strings.TrimSpace(poolID)
	if id == "" {
		return false, nil
	}
	b.mu.Lock()
	entry, ok := b.pools[id]
	if !ok {
		b.mu.Unlock()
		return false, nil
	}
	pinCount := b.pinnedCountLocked(id, entry)
	if pinCount > 0 && !force {
		b.mu.Unlock()
		return false, fmt.Errorf("%w: pool %q has %d active pinned transaction(s)", ErrPoolPinned, id, pinCount)
	}
	delete(b.pools, id)
	delete(b.pins, id)
	b.evicted++
	cb := b.onEvict
	b.mu.Unlock()
	if cb != nil {
		cb(id)
	}
	return true, nil
}

// RecordTelemetry atomically updates live query/connection/memory counters for poolID
// while preserving broker-managed pinned transaction state.
func (b *DBPoolBroker) RecordTelemetry(poolID string, deltaQueries uint64, activeConns, idleConns int, memoryBytes int64) (PoolEntry, error) {
	pid := strings.TrimSpace(poolID)
	if pid == "" || hasControlChars(pid) {
		return PoolEntry{}, errors.New("invalid pool id")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	entry, ok := b.pools[pid]
	if !ok {
		return PoolEntry{}, fmt.Errorf("db pool %q not found", pid)
	}
	entry.TotalQueries += deltaQueries
	if activeConns >= 0 {
		entry.ActiveConns = activeConns
	}
	if idleConns >= 0 {
		entry.IdleConns = idleConns
	}
	if memoryBytes >= 0 {
		entry.MemoryBytes = memoryBytes
	}
	entry.PinnedTxCount = b.pinnedCountLocked(pid, entry)
	entry.LastUsedAt = time.Now().UTC()
	entry.State = derivePoolState(entry)
	b.pools[pid] = entry
	return entry, nil
}

// RegisterDBPoolBrokerV2Handlers registers DBPoolBroker v2 transaction-pinning, telemetry,
// and force-aware eviction RPC handlers on s.
func RegisterDBPoolBrokerV2Handlers(s *Server, broker *DBPoolBroker) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if broker == nil {
		return nil
	}
	if err := s.Register("db.pool.pin", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID string `json:"poolId"`
			TxID   string `json:"txId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid db.pool.pin params")
		}
		entry, err := broker.PinTx(req.PoolID, req.TxID)
		if err != nil {
			return nil, err
		}
		_ = s.Publish("db.pool.pinned", map[string]any{"poolId": entry.ID, "txId": strings.TrimSpace(req.TxID), "pinnedTxCount": entry.PinnedTxCount})
		return entry, nil
	}); err != nil {
		return err
	}
	if err := s.Register("db.pool.unpin", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID string `json:"poolId"`
			TxID   string `json:"txId"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid db.pool.unpin params")
		}
		entry, err := broker.UnpinTx(req.PoolID, req.TxID)
		if err != nil {
			return nil, err
		}
		_ = s.Publish("db.pool.unpinned", map[string]any{"poolId": entry.ID, "txId": strings.TrimSpace(req.TxID), "pinnedTxCount": entry.PinnedTxCount})
		return entry, nil
	}); err != nil {
		return err
	}
	if err := s.Register("db.pool.evict_v2", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID string `json:"poolId"`
			Force  bool   `json:"force,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil || strings.TrimSpace(req.PoolID) == "" {
			return nil, errors.New("poolId is required")
		}
		evicted, err := broker.EvictV2(req.PoolID, req.Force)
		if err != nil {
			return nil, err
		}
		return map[string]any{"poolId": strings.TrimSpace(req.PoolID), "evicted": evicted, "forced": req.Force}, nil
	}); err != nil {
		return err
	}
	return s.Register("db.pool.telemetry", func(_ context.Context, params json.RawMessage) (any, error) {
		var req struct {
			PoolID       string `json:"poolId"`
			DeltaQueries uint64 `json:"deltaQueries,omitempty"`
			ActiveConns  int    `json:"activeConns"`
			IdleConns    int    `json:"idleConns"`
			MemoryBytes  int64  `json:"memoryBytes,omitempty"`
		}
		if len(params) == 0 || json.Unmarshal(params, &req) != nil {
			return nil, errors.New("invalid db.pool.telemetry params")
		}
		return broker.RecordTelemetry(req.PoolID, req.DeltaQueries, req.ActiveConns, req.IdleConns, req.MemoryBytes)
	})
}
