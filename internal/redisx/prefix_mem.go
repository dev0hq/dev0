package redisx

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	defaultPrefixMemKeys    = 500
	maxPrefixMemKeys        = 2000
	maxPrefixMemScanIters   = 64
	maxPrefixMemTreeDepth   = 6
	defaultPrefixSeparator  = ":"
	prefixMemCommandTimeout = 15 * time.Second
)

// PrefixMemNode represents one namespace bucket in a hierarchical Redis prefix memory tree.
type PrefixMemNode struct {
	Prefix      string          `json:"prefix"`
	KeyCount    int             `json:"keyCount"`
	MemoryBytes int64           `json:"memoryBytes"`
	Children    []PrefixMemNode `json:"children,omitempty"`
}

func normalizePrefixMemParams(sep string, maxKeys int) (string, int) {
	if sep == "" {
		sep = defaultPrefixSeparator
	}
	if maxKeys <= 0 {
		maxKeys = defaultPrefixMemKeys
	}
	if maxKeys > maxPrefixMemKeys {
		maxKeys = maxPrefixMemKeys
	}
	return sep, maxKeys
}

type prefixBuilderNode struct {
	prefix      string
	keyCount    int
	memoryBytes int64
	children    map[string]*prefixBuilderNode
}

func (n *prefixBuilderNode) toSortedSlice() []PrefixMemNode {
	if len(n.children) == 0 {
		return nil
	}
	out := make([]PrefixMemNode, 0, len(n.children))
	for _, ch := range n.children {
		out = append(out, PrefixMemNode{
			Prefix:      ch.prefix,
			KeyCount:    ch.keyCount,
			MemoryBytes: ch.memoryBytes,
			Children:    ch.toSortedSlice(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MemoryBytes != out[j].MemoryBytes {
			return out[i].MemoryBytes > out[j].MemoryBytes
		}
		if out[i].KeyCount != out[j].KeyCount {
			return out[i].KeyCount > out[j].KeyCount
		}
		return out[i].Prefix < out[j].Prefix
	})
	return out
}

func buildPrefixMemTree(entries []KeyMemoryEntry, sep string) []PrefixMemNode {
	if len(entries) == 0 {
		return []PrefixMemNode{}
	}
	root := &prefixBuilderNode{children: make(map[string]*prefixBuilderNode)}
	for _, entry := range entries {
		parts := strings.Split(entry.Key, sep)
		if len(parts) > maxPrefixMemTreeDepth {
			parts = parts[:maxPrefixMemTreeDepth]
		}
		cur := root
		var prefix string
		for i, part := range parts {
			if i == 0 {
				prefix = part
			} else {
				prefix = prefix + sep + part
			}
			if prefix == "" {
				prefix = "(empty)"
			}
			child, ok := cur.children[prefix]
			if !ok {
				child = &prefixBuilderNode{
					prefix:   prefix,
					children: make(map[string]*prefixBuilderNode),
				}
				cur.children[prefix] = child
			}
			child.keyCount++
			child.memoryBytes += entry.Bytes
			cur = child
		}
	}
	return root.toSortedSlice()
}

// AnalyzePrefixMemory performs bounded cursor SCAN + MEMORY USAGE sampling (max 2,000 keys)
// and aggregates memory footprint into a sorted separator-delimited prefix tree.
func AnalyzePrefixMemory(ctx context.Context, conn store.DBConnection, pw, sep string, maxKeys int) ([]PrefixMemNode, error) {
	return NewClient(nil).AnalyzePrefixMemory(ctx, conn, pw, sep, maxKeys)
}

// AnalyzePrefixMemory performs bounded cursor SCAN + MEMORY USAGE sampling using Client pooling and SSH dialing.
func (c *Client) AnalyzePrefixMemory(ctx context.Context, conn store.DBConnection, pw, sep string, maxKeys int) ([]PrefixMemNode, error) {
	separator, limit := normalizePrefixMemParams(sep, maxKeys)
	rc, release, err := c.acquire(conn, pw)
	if err != nil {
		return nil, err
	}
	defer release()

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, prefixMemCommandTimeout)
		defer cancel()
	}

	seen := make(map[string]struct{}, limit)
	keys := make([]string, 0, limit)
	scanNode := func(scanner interface {
		Scan(ctx context.Context, cursor uint64, match string, count int64) *redis.ScanCmd
	}, targetLimit int) error {
		var cursor uint64
		for iter := 0; iter < maxPrefixMemScanIters && len(keys) < targetLimit; iter++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			batchCount := int64(min(targetLimit-len(keys), 200))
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
			return nil, merr
		}
		if len(masters) > 0 {
			perShard := max(limit/len(masters), 1)
			for i, shard := range masters {
				if len(keys) >= limit {
					break
				}
				target := min(len(keys)+perShard, limit)
				if i == len(masters)-1 {
					target = limit
				}
				if err := scanNode(shard, target); err != nil {
					return nil, err
				}
			}
			for _, shard := range masters {
				if len(keys) >= limit {
					break
				}
				if err := scanNode(shard, limit); err != nil {
					return nil, err
				}
			}
		}
	} else {
		if err := scanNode(rc, limit); err != nil {
			return nil, err
		}
	}

	if len(keys) == 0 {
		return []PrefixMemNode{}, nil
	}

	pipe := rc.Pipeline()
	memCmds := make([]*redis.IntCmd, len(keys))
	for i, k := range keys {
		memCmds[i] = pipe.MemoryUsage(ctx, k)
	}
	_, _ = pipe.Exec(ctx)

	entries := make([]KeyMemoryEntry, 0, len(keys))
	var firstErr error
	for i, k := range keys {
		b, memErr := memCmds[i].Result()
		if memErr != nil {
			if firstErr == nil && !errors.Is(memErr, redis.Nil) {
				firstErr = memErr
			}
			continue
		}
		entries = append(entries, KeyMemoryEntry{Key: k, Bytes: b})
	}
	if len(entries) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return buildPrefixMemTree(entries, separator), nil
}
