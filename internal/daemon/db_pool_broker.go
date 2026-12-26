package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxTrackedPools = 256

// PoolEntry describes metadata for a shared database connection pool coordinated by dev0d.
// It contains strictly non-secret identifiers and telemetry (never passwords or DSNs).
type PoolEntry struct {
	ID           string    `json:"id"`
	ConnID       string    `json:"connId"`
	Driver       string    `json:"driver"`
	Label        string    `json:"label"`
	ActiveConns  int       `json:"activeConns"`
	IdleConns    int       `json:"idleConns"`
	TotalQueries uint64    `json:"totalQueries"`
	MemoryBytes  int64     `json:"memoryBytes,omitempty"`
	LastUsedAt   time.Time `json:"lastUsedAt"`
}

// PoolStats summarizes aggregate pool broker counts across tracked connections.
type PoolStats struct {
	TotalPools       int    `json:"totalPools"`
	TotalActiveConns int    `json:"totalActiveConns"`
	TotalIdleConns   int    `json:"totalIdleConns"`
	TotalQueries     uint64 `json:"totalQueries"`
	TotalMemoryBytes int64  `json:"totalMemoryBytes"`
	EvictedCount     uint64 `json:"evictedCount"`
}

// DBPoolBroker coordinates shared DB connection pool metadata and eviction across dev0 windows and CLI.
type DBPoolBroker struct {
	mu      sync.RWMutex
	pools   map[string]PoolEntry
	evicted uint64
	onEvict func(poolID string)
}

// NewDBPoolBroker constructs an empty DBPoolBroker.
func NewDBPoolBroker() *DBPoolBroker {
	return &DBPoolBroker{
		pools: make(map[string]PoolEntry),
	}
}

// SetOnEvict registers a callback invoked after a pool entry is evicted.
func (b *DBPoolBroker) SetOnEvict(fn func(poolID string)) {
	b.mu.Lock()
	b.onEvict = fn
	b.mu.Unlock()
}

// Upsert records or updates metadata for a tracked connection pool.
func (b *DBPoolBroker) Upsert(entry PoolEntry) error {
	id := strings.TrimSpace(entry.ID)
	if id == "" || hasControlChars(id) {
		return errors.New("invalid pool id")
	}
	entry.ID = id
	entry.ConnID = strings.TrimSpace(entry.ConnID)
	entry.Driver = strings.ToLower(strings.TrimSpace(entry.Driver))
	entry.Label = strings.TrimSpace(entry.Label)
	if entry.ActiveConns < 0 {
		entry.ActiveConns = 0
	}
	if entry.IdleConns < 0 {
		entry.IdleConns = 0
	}
	if entry.MemoryBytes < 0 {
		entry.MemoryBytes = 0
	}
	if entry.LastUsedAt.IsZero() {
		entry.LastUsedAt = time.Now().UTC()
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.pools[id]; !exists && len(b.pools) >= maxTrackedPools {
		// Evict least-recently-used pool entry to keep broker memory bounded.
		var oldestID string
		var oldestAt time.Time
		for k, v := range b.pools {
			if oldestID == "" || v.LastUsedAt.Before(oldestAt) {
				oldestID = k
				oldestAt = v.LastUsedAt
			}
		}
		if oldestID != "" {
			delete(b.pools, oldestID)
			b.evicted++
		}
	}
	b.pools[id] = entry
	return nil
}

// List returns a deterministic snapshot of all tracked pool entries sorted by ID.
func (b *DBPoolBroker) List() []PoolEntry {
	b.mu.RLock()
	out := make([]PoolEntry, 0, len(b.pools))
	for _, p := range b.pools {
		out = append(out, p)
	}
	b.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Evict removes a pool entry from the broker and fires the optional eviction callback.
func (b *DBPoolBroker) Evict(poolID string) bool {
	id := strings.TrimSpace(poolID)
	if id == "" {
		return false
	}
	b.mu.Lock()
	_, ok := b.pools[id]
	if ok {
		delete(b.pools, id)
		b.evicted++
	}
	cb := b.onEvict
	b.mu.Unlock()
	if ok && cb != nil {
		cb(id)
	}
	return ok
}

// Stats returns aggregate statistics across all tracked pools.
func (b *DBPoolBroker) Stats() PoolStats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	stats := PoolStats{
		TotalPools:   len(b.pools),
		EvictedCount: b.evicted,
	}
	for _, p := range b.pools {
		stats.TotalActiveConns += p.ActiveConns
		stats.TotalIdleConns += p.IdleConns
		stats.TotalQueries += p.TotalQueries
		stats.TotalMemoryBytes += p.MemoryBytes
	}
	return stats
}

// RegisterPoolBrokerUpsertHandler registers db.pool.upsert so active processes can report
// strictly non-secret pool telemetry into dev0d's DBPoolBroker.
func RegisterPoolBrokerUpsertHandler(s *Server, broker *DBPoolBroker) error {
	if s == nil {
		return errors.New("daemon server cannot be nil")
	}
	if broker == nil {
		return nil
	}
	return s.Register("db.pool.upsert", func(_ context.Context, params json.RawMessage) (any, error) {
		var entry PoolEntry
		if len(params) == 0 || json.Unmarshal(params, &entry) != nil {
			return nil, errors.New("invalid db.pool.upsert params")
		}
		if err := broker.Upsert(entry); err != nil {
			return nil, err
		}
		return map[string]any{"upserted": true, "poolId": strings.TrimSpace(entry.ID)}, nil
	})
}
