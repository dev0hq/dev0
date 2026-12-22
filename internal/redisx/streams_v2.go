package redisx

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// MaxStreamPendingCount caps XPENDING entries returned in one call.
	MaxStreamPendingCount int64 = 200
)

// StreamGroupInfo describes one consumer group returned by XINFO GROUPS.
type StreamGroupInfo struct {
	Name            string `json:"name"`
	Consumers       int64  `json:"consumers"`
	Pending         int64  `json:"pending"`
	LastDeliveredID string `json:"lastDeliveredId"`
	EntriesRead     int64  `json:"entriesRead"`
	Lag             int64  `json:"lag"`
}

// StreamPendingEntry describes one unacknowledged entry returned by XPENDING.
type StreamPendingEntry struct {
	ID         string `json:"id"`
	Consumer   string `json:"consumer"`
	IdleMs     int64  `json:"idleMs"`
	RetryCount int64  `json:"retryCount"`
}

// StreamRevRange executes XREVRANGE (newest-first) and XLEN for key with bounded count.
func (c *Client) StreamRevRange(conn store.DBConnection, password, key, start, end string, count int64) (StreamRangeResult, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return StreamRangeResult{}, fmt.Errorf("stream key is required")
	}
	if err := ValidateCommand("XREVRANGE", conn.ReadOnly, true); err != nil {
		return StreamRangeResult{}, err
	}
	start = strings.TrimSpace(start)
	if start == "" {
		start = "+"
	}
	end = strings.TrimSpace(end)
	if end == "" {
		end = "-"
	}
	if count <= 0 || count > MaxStreamRangeCount {
		count = 50
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return StreamRangeResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	length, err := rc.XLen(ctx, key).Result()
	if err != nil {
		return StreamRangeResult{}, err
	}
	msgs, err := rc.XRevRangeN(ctx, key, start, end, count).Result()
	if err != nil {
		return StreamRangeResult{}, err
	}
	return StreamRangeResult{
		Key:     key,
		Length:  length,
		Entries: convertXMessages(msgs),
	}, nil
}

// StreamTrim trims a Redis stream via XTRIM MAXLEN [~] maxLen and returns the removed entry count.
func (c *Client) StreamTrim(conn store.DBConnection, password, key string, maxLen int64, approx bool, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("stream key is required")
	}
	if maxLen < 0 {
		return 0, fmt.Errorf("maxLen must be >= 0")
	}
	if err := ValidateCommand("XTRIM", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if approx {
		return rc.XTrimMaxLenApprox(ctx, key, maxLen, 0).Result()
	}
	return rc.XTrimMaxLen(ctx, key, maxLen).Result()
}

// StreamInfoGroups executes read-only XINFO GROUPS for key.
func (c *Client) StreamInfoGroups(conn store.DBConnection, password, key string) ([]StreamGroupInfo, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("stream key is required")
	}
	if err := ValidateCommand("XINFO", conn.ReadOnly, true); err != nil {
		return nil, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	groups, err := rc.XInfoGroups(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	out := make([]StreamGroupInfo, 0, len(groups))
	for _, g := range groups {
		out = append(out, StreamGroupInfo{
			Name:            g.Name,
			Consumers:       g.Consumers,
			Pending:         g.Pending,
			LastDeliveredID: g.LastDeliveredID,
			EntriesRead:     g.EntriesRead,
			Lag:             g.Lag,
		})
	}
	return out, nil
}

// StreamPending executes read-only XPENDING for key and consumer group with bounded count.
func (c *Client) StreamPending(conn store.DBConnection, password, key, group string, count int64) ([]StreamPendingEntry, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("stream key is required")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, fmt.Errorf("consumer group name is required")
	}
	if err := ValidateCommand("XPENDING", conn.ReadOnly, true); err != nil {
		return nil, err
	}
	if count <= 0 || count > MaxStreamPendingCount {
		count = 50
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	entries, err := rc.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: key,
		Group:  group,
		Start:  "-",
		End:    "+",
		Count:  count,
	}).Result()
	if err != nil {
		return nil, err
	}
	out := make([]StreamPendingEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, StreamPendingEntry{
			ID:         e.ID,
			Consumer:   e.Consumer,
			IdleMs:     e.Idle.Milliseconds(),
			RetryCount: e.RetryCount,
		})
	}
	return out, nil
}

// StreamAck acknowledges one or more pending entry IDs via XACK, honoring ReadOnly and Safe Mode.
func (c *Client) StreamAck(conn store.DBConnection, password, key, group string, ids []string, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("stream key is required")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return 0, fmt.Errorf("consumer group name is required")
	}
	if err := ValidateCommand("XACK", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}
	cleanIDs := make([]string, 0, len(ids))
	for _, raw := range ids {
		if t := strings.TrimSpace(raw); t != "" {
			cleanIDs = append(cleanIDs, t)
		}
	}
	if len(cleanIDs) == 0 {
		return 0, fmt.Errorf("at least one stream entry ID is required")
	}
	if len(cleanIDs) > MaxStreamDelIDs {
		return 0, fmt.Errorf("too many stream entry IDs (%d; max %d)", len(cleanIDs), MaxStreamDelIDs)
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.XAck(ctx, key, group, cleanIDs...).Result()
}
