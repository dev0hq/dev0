package redisx

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	defaultMemorySampleKeys = 100
	maxMemorySampleKeys     = 500
	maxMemoryTopKeys        = 50
	maxMemoryScanIterations = 25
	defaultSlowlogCount     = 32
	maxSlowlogCount         = 128
)

// KeyMemoryEntry holds the sampled memory footprint of a single Redis key.
type KeyMemoryEntry struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	Bytes int64  `json:"bytes"`
}

// MemoryStats summarizes bounded SCAN + MEMORY USAGE sampling.
type MemoryStats struct {
	SampledKeys int              `json:"sampledKeys"`
	TotalBytes  int64            `json:"totalBytes"`
	TopKeys     []KeyMemoryEntry `json:"topKeys"`
}

// SlowlogEntry represents one entry returned by Redis SLOWLOG GET.
type SlowlogEntry struct {
	ID         int64    `json:"id"`
	Timestamp  string   `json:"timestamp"`
	DurationUs int64    `json:"durationUs"`
	Args       []string `json:"args"`
}

func normalizeMemoryMaxKeys(maxKeys int) int {
	if maxKeys <= 0 {
		return defaultMemorySampleKeys
	}
	if maxKeys > maxMemorySampleKeys {
		return maxMemorySampleKeys
	}
	return maxKeys
}

func normalizeSlowlogCount(count int64) int64 {
	if count <= 0 {
		return defaultSlowlogCount
	}
	if count > maxSlowlogCount {
		return maxSlowlogCount
	}
	return count
}

func ensureStatsContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, 8*time.Second)
}

// SampleMemoryUsage performs bounded cursor-based SCAN + MEMORY USAGE sampling.
// It uses only read-only safe commands (SCAN, MEMORY USAGE, TYPE) and caps maxKeys at 500.
func SampleMemoryUsage(ctx context.Context, conn store.DBConnection, password string, maxKeys int) (MemoryStats, error) {
	return NewClient(nil).SampleMemoryUsage(ctx, conn, password, maxKeys)
}

// SampleMemoryUsage performs bounded cursor-based SCAN + MEMORY USAGE sampling using Client pooling/SSH dialing.
func (c *Client) SampleMemoryUsage(ctx context.Context, conn store.DBConnection, password string, maxKeys int) (MemoryStats, error) {
	limit := normalizeMemoryMaxKeys(maxKeys)
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return MemoryStats{}, err
	}
	defer release()
	ctx, cancel := ensureStatsContext(ctx)
	defer cancel()

	seen := make(map[string]struct{}, limit)
	keys := make([]string, 0, limit)
	scanNode := func(scanner interface {
		Scan(ctx context.Context, cursor uint64, match string, count int64) *redis.ScanCmd
	}, targetLimit int) error {
		var cursor uint64
		for iter := 0; iter < maxMemoryScanIterations && len(keys) < targetLimit; iter++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			batchCount := int64(min(targetLimit-len(keys), 100))
			if batchCount < 10 {
				batchCount = 10
			}
			batch, next, err := scanner.Scan(ctx, cursor, "*", batchCount).Result()
			if err != nil {
				return err
			}
			for _, k := range batch {
				if len(keys) >= targetLimit {
					break
				}
				if _, exists := seen[k]; exists {
					continue
				}
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
			if next == 0 {
				break
			}
			cursor = next
		}
		return nil
	}

	if cc, ok := rc.(*redis.ClusterClient); ok {
		masters, merr := collectClusterMasters(ctx, cc)
		if merr != nil {
			return MemoryStats{}, merr
		}
		if len(masters) > 0 {
			perShard := max(limit/len(masters), 1)
			for i, shard := range masters {
				if len(keys) >= limit {
					break
				}
				shardTarget := min(len(keys)+perShard, limit)
				if i == len(masters)-1 {
					shardTarget = limit
				}
				if err := scanNode(shard, shardTarget); err != nil {
					return MemoryStats{}, err
				}
			}
			// If earlier shards had fewer keys than their share, allow remaining capacity across shards.
			for _, shard := range masters {
				if len(keys) >= limit {
					break
				}
				if err := scanNode(shard, limit); err != nil {
					return MemoryStats{}, err
				}
			}
		}
	} else {
		if err := scanNode(rc, limit); err != nil {
			return MemoryStats{}, err
		}
	}

	stats := MemoryStats{
		TopKeys: make([]KeyMemoryEntry, 0),
	}
	if len(keys) == 0 {
		return stats, nil
	}

	pipe := rc.Pipeline()
	memCmds := make([]*redis.IntCmd, len(keys))
	typeCmds := make([]*redis.StatusCmd, len(keys))
	for i, k := range keys {
		memCmds[i] = pipe.MemoryUsage(ctx, k)
		typeCmds[i] = pipe.Type(ctx, k)
	}
	_, _ = pipe.Exec(ctx)

	entries := make([]KeyMemoryEntry, 0, len(keys))
	var (
		total    int64
		firstErr error
	)
	for i, k := range keys {
		b, memErr := memCmds[i].Result()
		if memErr != nil {
			if firstErr == nil && !errors.Is(memErr, redis.Nil) {
				firstErr = memErr
			}
			continue
		}
		typ, _ := typeCmds[i].Result()
		entries = append(entries, KeyMemoryEntry{
			Key:   k,
			Type:  typ,
			Bytes: b,
		})
		total += b
	}
	if len(entries) == 0 && firstErr != nil {
		return MemoryStats{}, firstErr
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Bytes != entries[j].Bytes {
			return entries[i].Bytes > entries[j].Bytes
		}
		return entries[i].Key < entries[j].Key
	})

	stats.SampledKeys = len(entries)
	stats.TotalBytes = total
	if len(entries) > maxMemoryTopKeys {
		stats.TopKeys = entries[:maxMemoryTopKeys]
	} else {
		stats.TopKeys = entries
	}
	return stats, nil
}

// GetSlowlog fetches recent Redis SLOWLOG entries (read-only safe, capped at 128).
func GetSlowlog(ctx context.Context, conn store.DBConnection, password string, count int64) ([]SlowlogEntry, error) {
	return NewClient(nil).GetSlowlog(ctx, conn, password, count)
}

// GetSlowlog fetches recent Redis SLOWLOG entries using Client pooling/SSH dialing.
func (c *Client) GetSlowlog(ctx context.Context, conn store.DBConnection, password string, count int64) ([]SlowlogEntry, error) {
	limit := normalizeSlowlogCount(count)
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := ensureStatsContext(ctx)
	defer cancel()

	raw, err := rc.SlowLogGet(ctx, limit).Result()
	if err != nil {
		return nil, err
	}
	out := make([]SlowlogEntry, 0, len(raw))
	for _, entry := range raw {
		out = append(out, SlowlogEntry{
			ID:         entry.ID,
			Timestamp:  entry.Time.UTC().Format(time.RFC3339),
			DurationUs: entry.Duration.Microseconds(),
			Args:       RedactCommandArgs(entry.Args),
		})
	}
	return out, nil
}
