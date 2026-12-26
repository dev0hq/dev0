package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
)

// RedisMemoryStats samples key memory usage via bounded SCAN + MEMORY USAGE.
func (api *RedisAPI) RedisMemoryStats(connID string, maxKeys int) (redisx.MemoryStats, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.MemoryStats{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.MemoryStats{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return client.SampleMemoryUsage(ctx, c, pw, maxKeys)
}

// RedisSlowlog fetches recent read-only Redis SLOWLOG entries (capped at 128).
func (api *RedisAPI) RedisSlowlog(connID string, count int64) ([]redisx.SlowlogEntry, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 8*time.Second)
	defer cancel()
	return client.GetSlowlog(ctx, c, pw, count)
}

// RedisScanCursor lists keys using a cursor token (supporting composite cluster shard cursors).
func (api *RedisAPI) RedisScanCursor(connID, pattern, cursorToken string, count int64) (redisx.ScanResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.ScanResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.ScanResult{}, err
	}
	return client.ScanWithToken(c, pw, pattern, cursorToken, count)
}

// RedisKeyspaceDBs parses INFO keyspace and returns key counts per logical database (empty in cluster mode).
func (api *RedisAPI) RedisKeyspaceDBs(connID string) ([]redisx.KeyspaceDB, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	return client.KeyspaceDBs(c, pw)
}

// RedisSelectDB switches the active session's logical DB index (0-15) without mutating the saved connection.
func (api *RedisAPI) RedisSelectDB(connID string, dbIndex int) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if dbIndex < 0 || dbIndex > 15 {
		return fmt.Errorf("logical Redis DB index must be between 0 and 15")
	}
	c, _, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(c.Mode), "cluster") {
		return fmt.Errorf("cluster mode only supports logical DB 0")
	}
	api.m.mu.Lock()
	if api.m.dbOverrides == nil {
		api.m.dbOverrides = make(map[string]int)
	}
	api.m.dbOverrides[connID] = dbIndex
	api.m.mu.Unlock()
	return nil
}

// RedisAnalyzePrefixMemoryFiltered samples up to 2,000 keys matching pattern (capped at 64 SCAN iterations)
// and returns a prefix memory tree with total DB byte extrapolation metadata.
func (api *RedisAPI) RedisAnalyzePrefixMemoryFiltered(connID, sep, pattern string, maxKeys int) (redisx.PrefixMemReport, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.PrefixMemReport{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.PrefixMemReport{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return client.AnalyzePrefixMemoryFiltered(ctx, c, pw, sep, pattern, maxKeys)
}
