package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
)

// RedisListClusterShards returns sorted master shard addresses for a saved Redis connection.
func (api *RedisAPI) RedisListClusterShards(connID string) ([]string, error) {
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
	return client.ListClusterMasterAddrs(ctx, c, pw)
}

// RedisCaptureKeyspaceSnapshot captures a bounded, cursor-SCAN, redacted JSONL keyspace snapshot.
// Respects Safe Mode and ReadOnly validation (SCAN is read-only).
func (api *RedisAPI) RedisCaptureKeyspaceSnapshot(connID string, opts redisx.SnapshotOptions) (redisx.SnapshotResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.SnapshotResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.SnapshotResult{}, err
	}
	if err := redisx.ValidateCommand("SCAN 0", c.ReadOnly, deps.Config().SafeModeDefault); err != nil {
		return redisx.SnapshotResult{}, err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 15*time.Second)
	defer cancel()
	return client.CaptureKeyspaceSnapshot(ctx, c, pw, opts)
}

// RedisDiffKeyspaceSnapshots compares two redacted JSONL keyspace snapshots.
func (api *RedisAPI) RedisDiffKeyspaceSnapshots(baselineJSONL, candidateJSONL string, ignoreTTLDiff bool) (redisx.SnapshotDiffResult, error) {
	if _, _, err := api.m.state(); err != nil {
		return redisx.SnapshotDiffResult{}, err
	}
	return redisx.DiffKeyspaceSnapshots(baselineJSONL, candidateJSONL, ignoreTTLDiff)
}

// RedisStartShardMonitor starts a bounded (5-min auto-stop), redacted single-shard MONITOR stream
// emitting "redis:monitor-line". Strictly gated by redisx.ValidateCommand (Safe Mode & ReadOnly)
// and unified db.IsProdEnv confirmProd.
func (api *RedisAPI) RedisStartShardMonitor(connID, shardAddr string, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	id := strings.TrimSpace(connID)
	if id == "" {
		return fmt.Errorf("redis connection id required")
	}
	c, pw, err := api.m.resolveConn(deps, id)
	if err != nil {
		return err
	}
	if err := redisx.ValidateCommand("MONITOR", c.ReadOnly, deps.Config().SafeModeDefault); err != nil {
		return err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "MONITOR"); err != nil {
		return err
	}
	parentCtx := deps.StopCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	return client.StartClusterShardMonitor(parentCtx, id, c, pw, shardAddr, func(line string) {
		ev := RedisMonitorEvent{
			ConnID:    id,
			Line:      line,
			Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
		}
		Publish(deps.Bus, "redis:monitor-line", ev)
		if deps.EventsEmit != nil {
			deps.EventsEmit("redis:monitor-line", ev)
		}
	})
}
