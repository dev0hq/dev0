package redisx

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

// ParseClusterCursor parses a composite cluster scan cursor ("shardIdx:cursor" or plain uint64).
func ParseClusterCursor(token string) (int, uint64, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" || trimmed == "0" {
		return 0, 0, nil
	}
	if idx, rawCur, ok := strings.Cut(trimmed, ":"); ok {
		shardIdx, err := strconv.Atoi(idx)
		if err != nil || shardIdx < 0 {
			return 0, 0, fmt.Errorf("invalid cluster cursor shard %q", token)
		}
		cur, err := strconv.ParseUint(rawCur, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("invalid cluster cursor offset %q", token)
		}
		return shardIdx, cur, nil
	}
	cur, err := strconv.ParseUint(trimmed, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid scan cursor %q", token)
	}
	return 0, cur, nil
}

// FormatClusterCursor builds a composite shard cursor token for cluster SCAN pagination.
func FormatClusterCursor(shardIdx int, cursor uint64) string {
	return fmt.Sprintf("%d:%d", shardIdx, cursor)
}

func collectClusterMasters(ctx context.Context, cc *redis.ClusterClient) ([]*redis.Client, error) {
	var (
		mu      sync.Mutex
		masters []*redis.Client
	)
	if err := cc.ForEachMaster(ctx, func(_ context.Context, shard *redis.Client) error {
		mu.Lock()
		masters = append(masters, shard)
		mu.Unlock()
		return nil
	}); err != nil {
		return nil, err
	}
	sort.Slice(masters, func(i, j int) bool {
		return masters[i].Options().Addr < masters[j].Options().Addr
	})
	return masters, nil
}

func scanClusterMasters(ctx context.Context, cc *redis.ClusterClient, pattern, cursorToken string, count int64) ([]string, uint64, string, error) {
	shardIdx, shardCursor, err := ParseClusterCursor(cursorToken)
	if err != nil {
		return nil, 0, "", err
	}
	masters, err := collectClusterMasters(ctx, cc)
	if err != nil {
		return nil, 0, "", err
	}
	if len(masters) == 0 || shardIdx >= len(masters) {
		return []string{}, 0, "0", nil
	}

	seen := make(map[string]struct{}, count)
	keys := make([]string, 0, count)
	const maxStepsPerPage = 32
	steps := 0

	for shardIdx < len(masters) && len(keys) < int(count) && steps < maxStepsPerPage {
		if err := ctx.Err(); err != nil {
			return nil, 0, "", err
		}
		steps++
		remaining := count - int64(len(keys))
		if remaining < 10 {
			remaining = 10
		}
		batch, next, err := masters[shardIdx].Scan(ctx, shardCursor, pattern, remaining).Result()
		if err != nil {
			return nil, 0, "", err
		}
		for _, k := range batch {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
		}
		if next == 0 {
			shardIdx++
			shardCursor = 0
		} else {
			shardCursor = next
		}
	}

	if shardIdx >= len(masters) {
		return keys, 0, "0", nil
	}
	nextTok := FormatClusterCursor(shardIdx, shardCursor)
	legacyCur := shardCursor
	if legacyCur == 0 {
		legacyCur = uint64(shardIdx)
	}
	return keys, legacyCur, nextTok, nil
}

// ScanWithToken lists keys matching pattern using non-blocking cursor SCAN, supporting composite cluster cursors.
func (c *Client) ScanWithToken(conn store.DBConnection, password, pattern, cursorToken string, count int64) (ScanResult, error) {
	if pattern == "" {
		pattern = "*"
	}
	if count <= 0 || count > 500 {
		count = 100
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return ScanResult{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	var (
		keys    []string
		next    uint64
		nextTok string
	)
	if cc, ok := rc.(*redis.ClusterClient); ok {
		keys, next, nextTok, err = scanClusterMasters(ctx, cc, pattern, cursorToken, count)
		if err != nil {
			return ScanResult{}, err
		}
	} else {
		_, cursor, perr := ParseClusterCursor(cursorToken)
		if perr != nil {
			return ScanResult{}, perr
		}
		keys, next, err = rc.Scan(ctx, cursor, pattern, count).Result()
		if err != nil {
			return ScanResult{}, err
		}
		nextTok = strconv.FormatUint(next, 10)
	}

	pipe := rc.Pipeline()
	typeCmds := make([]*redis.StatusCmd, len(keys))
	ttlCmds := make([]*redis.DurationCmd, len(keys))
	for i, k := range keys {
		typeCmds[i] = pipe.Type(ctx, k)
		ttlCmds[i] = pipe.PTTL(ctx, k)
	}
	if len(keys) > 0 {
		_, _ = pipe.Exec(ctx)
	}
	out := make([]KeyInfo, 0, len(keys))
	for i, k := range keys {
		typ, _ := typeCmds[i].Result()
		ttl, _ := ttlCmds[i].Result()
		out = append(out, KeyInfo{Key: k, Type: typ, TTLMs: ttl.Milliseconds()})
	}
	return ScanResult{Keys: out, Cursor: next, NextCursor: nextTok}, nil
}

// TestConnection verifies Redis connectivity via PING, inspects server version, and reads DBSIZE (across all masters in cluster mode).
func (c *Client) TestConnection(conn store.DBConnection, password string) (TestResult, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return TestResult{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	start := time.Now()
	if err := rc.Ping(ctx).Err(); err != nil {
		return TestResult{}, err
	}
	latencyMs := time.Since(start).Milliseconds()

	mode := normalizeRedisMode(conn.Mode)
	version := ""
	if infoRaw, ierr := rc.Info(ctx, "server").Result(); ierr == nil {
		for _, line := range strings.Split(infoRaw, "\n") {
			line = strings.TrimSpace(line)
			if v, ok := strings.CutPrefix(line, "redis_version:"); ok {
				version = strings.TrimSpace(v)
				break
			}
		}
	}

	var (
		dbSize int64
		shards int
	)
	if cc, ok := rc.(*redis.ClusterClient); ok {
		masters, merr := collectClusterMasters(ctx, cc)
		if merr != nil {
			return TestResult{}, merr
		}
		shards = len(masters)
		for _, shard := range masters {
			if n, serr := shard.DBSize(ctx).Result(); serr == nil {
				dbSize += n
			}
		}
	} else {
		if n, serr := rc.DBSize(ctx).Result(); serr == nil {
			dbSize = n
		}
	}

	proto := 2
	if conn.Protocol == 3 {
		proto = 3
	}
	modules := detectModulesWithClient(ctx, rc)
	return TestResult{
		Mode:      mode,
		Version:   version,
		DBSize:    dbSize,
		LatencyMs: latencyMs,
		Shards:    shards,
		Protocol:  proto,
		Modules:   modules,
		HasJSON:   HasRedisJSON(modules),
		HasSearch: HasRediSearch(modules),
	}, nil
}

// ParseKeyspaceInfo parses Redis INFO keyspace output into sorted logical DB summaries.
func ParseKeyspaceInfo(raw string) []KeyspaceDB {
	out := make([]KeyspaceDB, 0)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "db") {
			continue
		}
		dbPart, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		dbNum, err := strconv.Atoi(strings.TrimPrefix(dbPart, "db"))
		if err != nil || dbNum < 0 {
			continue
		}
		entry := KeyspaceDB{DB: dbNum}
		for _, kv := range strings.Split(rest, ",") {
			k, v, hasEq := strings.Cut(strings.TrimSpace(kv), "=")
			if !hasEq {
				continue
			}
			n, nerr := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if nerr != nil {
				continue
			}
			switch strings.TrimSpace(k) {
			case "keys":
				entry.Keys = n
			case "expires":
				entry.Expires = n
			case "avg_ttl":
				entry.AvgTTL = n
			}
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DB < out[j].DB })
	return out
}

// KeyspaceDBs queries INFO keyspace and returns key counts per logical DB (empty in cluster mode).
func (c *Client) KeyspaceDBs(conn store.DBConnection, password string) ([]KeyspaceDB, error) {
	if normalizeRedisMode(conn.Mode) == "cluster" {
		return []KeyspaceDB{}, nil
	}
	raw, err := c.GetInfo(conn, password, "keyspace")
	if err != nil {
		return nil, err
	}
	return ParseKeyspaceInfo(raw), nil
}
