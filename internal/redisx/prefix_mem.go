package redisx

import (
	"context"
	"errors"
	"fmt"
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

// PrefixMemReport wraps a filtered prefix memory tree with sampling metadata and estimated total bytes.
type PrefixMemReport struct {
	Pattern             string          `json:"pattern"`
	Separator           string          `json:"separator"`
	SampledKeys         int             `json:"sampledKeys"`
	SampledBytes        int64           `json:"sampledBytes"`
	AvgBytesPerKey      int64           `json:"avgBytesPerKey"`
	TotalDBKeys         int64           `json:"totalDbKeys"`
	EstimatedTotalBytes int64           `json:"estimatedTotalBytes"`
	EstimatedExact      bool            `json:"estimatedExact"`
	EstimationNote      string          `json:"estimationNote,omitempty"`
	ScanIterations      int             `json:"scanIterations"`
	Truncated           bool            `json:"truncated"`
	Nodes               []PrefixMemNode `json:"nodes"`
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

func normalizePrefixMemPattern(pattern string) string {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return "*"
	}
	return p
}

// computePrefixMemEstimate extrapolates total bytes cleanly when scanning "*" and truncated.
func computePrefixMemEstimate(pattern string, sampledKeys int, sampledBytes, totalDBKeys int64, truncated bool) (estimated int64, avg int64, exact bool, note string) {
	if sampledKeys <= 0 {
		return 0, 0, !truncated, ""
	}
	avg = sampledBytes / int64(sampledKeys)
	if !truncated {
		return sampledBytes, avg, true, ""
	}
	if pattern == "*" && totalDBKeys > int64(sampledKeys) {
		ratio := float64(totalDBKeys) / float64(sampledKeys)
		extrap := float64(sampledBytes) * ratio
		if extrap > float64(1<<62) {
			return 1 << 62, avg, false, "Extrapolated from DBSIZE and sampled average (clamped)"
		}
		return int64(extrap), avg, false, fmt.Sprintf("Extrapolated across %d DB keys from %d sampled", totalDBKeys, sampledKeys)
	}
	return sampledBytes, avg, false, "Sampled subset only (pattern match total unavailable)"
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
	report, err := c.AnalyzePrefixMemoryFiltered(ctx, conn, pw, sep, "*", maxKeys)
	if err != nil {
		return nil, err
	}
	return report.Nodes, nil
}

// AnalyzePrefixMemoryFiltered performs bounded cursor SCAN MATCH + MEMORY USAGE sampling
// (capped at 2,000 keys and 64 SCAN iterations) and extrapolates total DB byte usage when truncated.
func AnalyzePrefixMemoryFiltered(ctx context.Context, conn store.DBConnection, pw, sep, pattern string, maxKeys int) (PrefixMemReport, error) {
	return NewClient(nil).AnalyzePrefixMemoryFiltered(ctx, conn, pw, sep, pattern, maxKeys)
}

// AnalyzePrefixMemoryFiltered performs bounded filtered cursor SCAN + MEMORY USAGE sampling
// using Client pooling and SSH dialing.
func (c *Client) AnalyzePrefixMemoryFiltered(ctx context.Context, conn store.DBConnection, pw, sep, pattern string, maxKeys int) (PrefixMemReport, error) {
	separator, limit := normalizePrefixMemParams(sep, maxKeys)
	matchPattern := normalizePrefixMemPattern(pattern)
	rc, release, err := c.acquire(conn, pw)
	if err != nil {
		return PrefixMemReport{}, err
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
	scanIters := 0
	truncated := false
	scanNode := func(scanner interface {
		Scan(ctx context.Context, cursor uint64, match string, count int64) *redis.ScanCmd
	}, startCursor uint64, targetLimit int) (uint64, bool, error) {
		cursor := startCursor
		for iter := 0; iter < maxPrefixMemScanIters && len(keys) < targetLimit; iter++ {
			if err := ctx.Err(); err != nil {
				return cursor, false, err
			}
			batchCount := int64(min(targetLimit-len(keys), 200))
			if batchCount < 10 {
				batchCount = 10
			}
			scanIters++
			batch, next, err := scanner.Scan(ctx, cursor, matchPattern, batchCount).Result()
			if err != nil {
				return cursor, false, err
			}
			for _, k := range batch {
				if len(keys) >= targetLimit {
					truncated = true
					break
				}
				if _, exists := seen[k]; exists {
					continue
				}
				seen[k] = struct{}{}
				keys = append(keys, k)
			}
			cursor = next
			if next == 0 {
				return 0, true, nil
			}
		}
		if cursor != 0 {
			truncated = true
		}
		return cursor, cursor == 0, nil
	}

	var totalDBKeys int64
	if cc, ok := rc.(*redis.ClusterClient); ok {
		masters, merr := collectClusterMasters(ctx, cc)
		if merr != nil {
			return PrefixMemReport{}, merr
		}
		for _, shard := range masters {
			if n, derr := shard.DBSize(ctx).Result(); derr == nil {
				totalDBKeys += n
			}
		}
		if len(masters) > 0 {
			cursors := make([]uint64, len(masters))
			exhausted := make([]bool, len(masters))
			perShard := max(limit/len(masters), 1)
			for i, shard := range masters {
				if len(keys) >= limit {
					truncated = true
					break
				}
				target := min(len(keys)+perShard, limit)
				if i == len(masters)-1 {
					target = limit
				}
				nextCur, done, err := scanNode(shard, cursors[i], target)
				if err != nil {
					return PrefixMemReport{}, err
				}
				cursors[i] = nextCur
				exhausted[i] = done
			}
			for i, shard := range masters {
				if len(keys) >= limit {
					break
				}
				if exhausted[i] {
					continue
				}
				nextCur, done, err := scanNode(shard, cursors[i], limit)
				if err != nil {
					return PrefixMemReport{}, err
				}
				cursors[i] = nextCur
				exhausted[i] = done
			}
		}
	} else {
		if n, derr := rc.DBSize(ctx).Result(); derr == nil {
			totalDBKeys = n
		}
		if _, _, err := scanNode(rc, 0, limit); err != nil {
			return PrefixMemReport{}, err
		}
	}

	if len(keys) == 0 {
		return PrefixMemReport{
			Pattern:        matchPattern,
			Separator:      separator,
			TotalDBKeys:    totalDBKeys,
			ScanIterations: scanIters,
			Truncated:      truncated,
			EstimatedExact: !truncated,
			Nodes:          []PrefixMemNode{},
		}, nil
	}

	pipe := rc.Pipeline()
	memCmds := make([]*redis.IntCmd, len(keys))
	for i, k := range keys {
		memCmds[i] = pipe.MemoryUsage(ctx, k)
	}
	_, _ = pipe.Exec(ctx)

	entries := make([]KeyMemoryEntry, 0, len(keys))
	var sampledBytes int64
	var firstErr error
	for i, k := range keys {
		b, memErr := memCmds[i].Result()
		if memErr != nil {
			if firstErr == nil && !errors.Is(memErr, redis.Nil) {
				firstErr = memErr
			}
			continue
		}
		sampledBytes += b
		entries = append(entries, KeyMemoryEntry{Key: k, Bytes: b})
	}
	if len(entries) == 0 && firstErr != nil {
		return PrefixMemReport{}, firstErr
	}
	estimated, avg, exact, note := computePrefixMemEstimate(matchPattern, len(entries), sampledBytes, totalDBKeys, truncated)
	return PrefixMemReport{
		Pattern:             matchPattern,
		Separator:           separator,
		SampledKeys:         len(entries),
		SampledBytes:        sampledBytes,
		AvgBytesPerKey:      avg,
		TotalDBKeys:         totalDBKeys,
		EstimatedTotalBytes: estimated,
		EstimatedExact:      exact,
		EstimationNote:      note,
		ScanIterations:      scanIters,
		Truncated:           truncated,
		Nodes:               buildPrefixMemTree(entries, separator),
	}, nil
}
