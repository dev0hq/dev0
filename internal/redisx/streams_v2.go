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

// StreamAutoClaimResult holds entries reclaimed by XAUTOCLAIM plus the next cursor and deleted IDs.
type StreamAutoClaimResult struct {
	NextStart  string        `json:"nextStart"`
	Entries    []StreamEntry `json:"entries"`
	DeletedIDs []string      `json:"deletedIds,omitempty"`
}

// StreamLagAlert reports a consumer group whose lag exceeds a configured threshold.
type StreamLagAlert struct {
	Group    string `json:"group"`
	Lag      int64  `json:"lag"`
	Pending  int64  `json:"pending"`
	Severity string `json:"severity"` // warn | err
	Message  string `json:"message"`
}

// EvaluateStreamLagAlerts returns alerts for groups whose lag or pending count meets or exceeds threshold.
func EvaluateStreamLagAlerts(groups []StreamGroupInfo, threshold int64) []StreamLagAlert {
	if threshold <= 0 {
		threshold = 100
	}
	alerts := make([]StreamLagAlert, 0)
	for _, g := range groups {
		metric := g.Lag
		kind := "lag"
		if metric < g.Pending {
			metric = g.Pending
			kind = "pending"
		}
		if metric < threshold {
			continue
		}
		severity := "warn"
		if metric >= threshold*5 {
			severity = "err"
		}
		alerts = append(alerts, StreamLagAlert{
			Group:    g.Name,
			Lag:      g.Lag,
			Pending:  g.Pending,
			Severity: severity,
			Message:  fmt.Sprintf("group %q %s is %d (threshold %d)", g.Name, kind, metric, threshold),
		})
	}
	return alerts
}

// StreamGroupCreate creates a Redis stream consumer group via XGROUP CREATE [MKSTREAM].
func (c *Client) StreamGroupCreate(conn store.DBConnection, password, key, group, startID string, mkStream, safeMode bool) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return fmt.Errorf("stream key is required")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return fmt.Errorf("consumer group name is required")
	}
	startID = strings.TrimSpace(startID)
	if startID == "" {
		startID = "$"
	}
	if err := ValidateCommand("XGROUP", conn.ReadOnly, safeMode); err != nil {
		return err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	if mkStream {
		return rc.XGroupCreateMkStream(ctx, key, group, startID).Err()
	}
	return rc.XGroupCreate(ctx, key, group, startID).Err()
}

// StreamGroupDestroy removes a Redis stream consumer group via XGROUP DESTROY.
func (c *Client) StreamGroupDestroy(conn store.DBConnection, password, key, group string, safeMode bool) (int64, error) {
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
	if err := ValidateCommand("XGROUP", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.XGroupDestroy(ctx, key, group).Result()
}

// StreamClaim transfers ownership of pending stream entries to consumer via XCLAIM.
func (c *Client) StreamClaim(conn store.DBConnection, password, key, group, consumer string, minIdleMs int64, ids []string, safeMode bool) ([]StreamEntry, error) {
	if conn.ReadOnly {
		return nil, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, fmt.Errorf("stream key is required")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return nil, fmt.Errorf("consumer group name is required")
	}
	consumer = strings.TrimSpace(consumer)
	if consumer == "" {
		return nil, fmt.Errorf("consumer name is required")
	}
	if minIdleMs < 0 {
		minIdleMs = 0
	}
	if err := ValidateCommand("XCLAIM", conn.ReadOnly, safeMode); err != nil {
		return nil, err
	}
	cleanIDs := make([]string, 0, len(ids))
	for _, raw := range ids {
		if t := strings.TrimSpace(raw); t != "" {
			cleanIDs = append(cleanIDs, t)
		}
	}
	if len(cleanIDs) == 0 {
		return nil, fmt.Errorf("at least one stream entry ID is required")
	}
	if len(cleanIDs) > MaxStreamDelIDs {
		return nil, fmt.Errorf("too many stream entry IDs (%d; max %d)", len(cleanIDs), MaxStreamDelIDs)
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	msgs, err := rc.XClaim(ctx, &redis.XClaimArgs{
		Stream:   key,
		Group:    group,
		Consumer: consumer,
		MinIdle:  time.Duration(minIdleMs) * time.Millisecond,
		Messages: cleanIDs,
	}).Result()
	if err != nil {
		return nil, err
	}
	return convertXMessages(msgs), nil
}

// StreamAutoClaim reclaims idle pending entries for consumer via XAUTOCLAIM.
func (c *Client) StreamAutoClaim(conn store.DBConnection, password, key, group, consumer string, minIdleMs int64, start string, count int64, safeMode bool) (StreamAutoClaimResult, error) {
	if conn.ReadOnly {
		return StreamAutoClaimResult{}, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return StreamAutoClaimResult{}, fmt.Errorf("stream key is required")
	}
	group = strings.TrimSpace(group)
	if group == "" {
		return StreamAutoClaimResult{}, fmt.Errorf("consumer group name is required")
	}
	consumer = strings.TrimSpace(consumer)
	if consumer == "" {
		return StreamAutoClaimResult{}, fmt.Errorf("consumer name is required")
	}
	if minIdleMs < 0 {
		minIdleMs = 0
	}
	start = strings.TrimSpace(start)
	if start == "" {
		start = "0-0"
	}
	if count <= 0 || count > MaxStreamPendingCount {
		count = 50
	}
	if err := ValidateCommand("XAUTOCLAIM", conn.ReadOnly, safeMode); err != nil {
		return StreamAutoClaimResult{}, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return StreamAutoClaimResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	rawRes, err := rc.Do(ctx, "XAUTOCLAIM", key, group, consumer, minIdleMs, start, "COUNT", count).Slice()
	if err != nil {
		return StreamAutoClaimResult{}, err
	}
	res := StreamAutoClaimResult{Entries: make([]StreamEntry, 0)}
	if len(rawRes) >= 1 {
		res.NextStart = fmt.Sprint(rawRes[0])
	}
	if len(rawRes) >= 2 {
		if items, ok := rawRes[1].([]any); ok {
			msgs := make([]redis.XMessage, 0, len(items))
			for _, it := range items {
				pair, ok := it.([]any)
				if !ok || len(pair) < 2 {
					continue
				}
				msg := redis.XMessage{
					ID:     fmt.Sprint(pair[0]),
					Values: make(map[string]any),
				}
				switch fv := pair[1].(type) {
				case []any:
					for i := 0; i+1 < len(fv); i += 2 {
						msg.Values[fmt.Sprint(fv[i])] = fv[i+1]
					}
				case map[any]any:
					for mk, mv := range fv {
						msg.Values[fmt.Sprint(mk)] = mv
					}
				case map[string]any:
					msg.Values = fv
				}
				msgs = append(msgs, msg)
			}
			res.Entries = convertXMessages(msgs)
		}
	}
	if len(rawRes) >= 3 {
		if delItems, ok := rawRes[2].([]any); ok && len(delItems) > 0 {
			res.DeletedIDs = make([]string, 0, len(delItems))
			for _, d := range delItems {
				res.DeletedIDs = append(res.DeletedIDs, fmt.Sprint(d))
			}
		}
	}
	return res, nil
}
