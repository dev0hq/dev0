package app

import (
	"context"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
)

// RedisMemoryStats samples key memory usage via bounded SCAN + MEMORY USAGE.
func (api *RedisAPI) RedisMemoryStats(connID string, maxKeys int) (redisx.MemoryStats, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.MemoryStats{}, err
	}
	c, pw, err := deps.ResolveConn(connID)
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
	c, pw, err := deps.ResolveConn(connID)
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
