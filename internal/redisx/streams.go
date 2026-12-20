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
	// MaxStreamRangeCount caps XRANGE entries returned in one call.
	MaxStreamRangeCount int64 = 500
	// MaxStreamFields caps the number of fields allowed in one XADD entry.
	MaxStreamFields = 128
	// MaxStreamDelIDs caps the number of entry IDs deleted in one XDEL call.
	MaxStreamDelIDs = 500
	// MaxPFKeys caps the number of keys passed to PFCOUNT.
	MaxPFKeys = 64
	// MaxPFElements caps the number of elements passed to PFADD in one call.
	MaxPFElements = 500
	// MaxBitmapOffset caps bitmap GETBIT/SETBIT offsets (16,777,216 bits = 2 MiB max allocation).
	MaxBitmapOffset int64 = 1 << 24
)

// StreamEntry represents one entry inside a Redis stream.
type StreamEntry struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
}

// StreamRangeResult holds stream length metadata plus the requested XRANGE slice.
type StreamRangeResult struct {
	Key     string        `json:"key"`
	Length  int64         `json:"length"`
	Entries []StreamEntry `json:"entries"`
}

func convertXMessages(msgs []redis.XMessage) []StreamEntry {
	out := make([]StreamEntry, 0, len(msgs))
	for _, msg := range msgs {
		vals := make(map[string]string, len(msg.Values))
		for k, v := range msg.Values {
			var s string
			switch typed := v.(type) {
			case string:
				s = typed
			case []byte:
				s = string(typed)
			default:
				s = fmt.Sprint(v)
			}
			vals[k] = truncateRedisText(s, maxRedisStringBytes)
		}
		out = append(out, StreamEntry{
			ID:     msg.ID,
			Values: vals,
		})
	}
	return out
}

// StreamRange executes XRANGE and XLEN for key with bounded count.
func (c *Client) StreamRange(conn store.DBConnection, password, key, start, end string, count int64) (StreamRangeResult, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return StreamRangeResult{}, fmt.Errorf("stream key is required")
	}
	if err := ValidateCommand("XRANGE", conn.ReadOnly, true); err != nil {
		return StreamRangeResult{}, err
	}
	start = strings.TrimSpace(start)
	if start == "" {
		start = "-"
	}
	end = strings.TrimSpace(end)
	if end == "" {
		end = "+"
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
	msgs, err := rc.XRangeN(ctx, key, start, end, count).Result()
	if err != nil {
		return StreamRangeResult{}, err
	}
	return StreamRangeResult{
		Key:     key,
		Length:  length,
		Entries: convertXMessages(msgs),
	}, nil
}

// StreamAdd appends an entry to a Redis stream via XADD, respecting read-only and Safe Mode rules.
func (c *Client) StreamAdd(conn store.DBConnection, password, key, id string, fields map[string]string, safeMode bool) (string, error) {
	if conn.ReadOnly {
		return "", fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return "", fmt.Errorf("stream key is required")
	}
	if err := ValidateCommand("XADD", conn.ReadOnly, safeMode); err != nil {
		return "", err
	}
	if len(fields) == 0 {
		return "", fmt.Errorf("at least one stream field is required")
	}
	if len(fields) > MaxStreamFields {
		return "", fmt.Errorf("too many stream fields (%d; max %d)", len(fields), MaxStreamFields)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		id = "*"
	}
	values := make(map[string]any, len(fields))
	for k, v := range fields {
		if strings.TrimSpace(k) == "" {
			return "", fmt.Errorf("stream field name cannot be empty")
		}
		values[k] = v
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return "", err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.XAdd(ctx, &redis.XAddArgs{
		Stream: key,
		ID:     id,
		Values: values,
	}).Result()
}

// StreamDel deletes one or more entry IDs from a Redis stream via XDEL.
func (c *Client) StreamDel(conn store.DBConnection, password, key string, ids []string, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("stream key is required")
	}
	if err := ValidateCommand("XDEL", conn.ReadOnly, safeMode); err != nil {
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

	return rc.XDel(ctx, key, cleanIDs...).Result()
}

// PFCount returns the approximate cardinality across one or more HyperLogLog keys.
func (c *Client) PFCount(conn store.DBConnection, password string, keys []string) (int64, error) {
	if err := ValidateCommand("PFCOUNT", conn.ReadOnly, true); err != nil {
		return 0, err
	}
	cleanKeys := make([]string, 0, len(keys))
	for _, raw := range keys {
		if t := strings.TrimSpace(raw); t != "" {
			cleanKeys = append(cleanKeys, t)
		}
	}
	if len(cleanKeys) == 0 {
		return 0, fmt.Errorf("at least one HyperLogLog key is required")
	}
	if len(cleanKeys) > MaxPFKeys {
		return 0, fmt.Errorf("too many HyperLogLog keys (%d; max %d)", len(cleanKeys), MaxPFKeys)
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.PFCount(ctx, cleanKeys...).Result()
}

// PFAdd inserts elements into a HyperLogLog key via PFADD.
func (c *Client) PFAdd(conn store.DBConnection, password, key string, elements []string, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("HyperLogLog key is required")
	}
	if err := ValidateCommand("PFADD", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}
	if len(elements) == 0 {
		return 0, fmt.Errorf("at least one element is required")
	}
	if len(elements) > MaxPFElements {
		return 0, fmt.Errorf("too many elements (%d; max %d)", len(elements), MaxPFElements)
	}
	args := make([]any, len(elements))
	for i, el := range elements {
		args[i] = el
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.PFAdd(ctx, key, args...).Result()
}

// BitCount counts set bits in key across [start, end] using BYTE or BIT indexing.
func (c *Client) BitCount(conn store.DBConnection, password, key string, start, end int64, useBit bool) (int64, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("bitmap key is required")
	}
	if err := ValidateCommand("BITCOUNT", conn.ReadOnly, true); err != nil {
		return 0, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	var opts *redis.BitCount
	if start != 0 || end != -1 || useBit {
		unit := redis.BitCountIndexByte
		if useBit {
			unit = redis.BitCountIndexBit
		}
		opts = &redis.BitCount{
			Start: start,
			End:   end,
			Unit:  unit,
		}
	}
	return rc.BitCount(ctx, key, opts).Result()
}

// GetBit returns the bit value (0 or 1) at a bounded offset.
func (c *Client) GetBit(conn store.DBConnection, password, key string, offset int64) (int64, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("bitmap key is required")
	}
	if offset < 0 || offset > MaxBitmapOffset {
		return 0, fmt.Errorf("bitmap offset %d out of range (0..%d)", offset, MaxBitmapOffset)
	}
	if err := ValidateCommand("GETBIT", conn.ReadOnly, true); err != nil {
		return 0, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.GetBit(ctx, key, offset).Result()
}

// SetBit sets or clears the bit at a bounded offset and returns the previous value.
func (c *Client) SetBit(conn store.DBConnection, password, key string, offset int64, value int, safeMode bool) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return 0, fmt.Errorf("bitmap key is required")
	}
	if offset < 0 || offset > MaxBitmapOffset {
		return 0, fmt.Errorf("bitmap offset %d out of range (0..%d)", offset, MaxBitmapOffset)
	}
	if value != 0 && value != 1 {
		return 0, fmt.Errorf("bitmap value must be 0 or 1 (got %d)", value)
	}
	if err := ValidateCommand("SETBIT", conn.ReadOnly, safeMode); err != nil {
		return 0, err
	}

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.SetBit(ctx, key, offset, value).Result()
}
