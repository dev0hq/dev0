package redisx

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	// MaxCollectionPageSize caps collection scan/range page sizes.
	MaxCollectionPageSize int64 = 500
	// DefaultCollectionPageSize is used when a caller passes count <= 0.
	DefaultCollectionPageSize int64 = 100
	// MaxCollectionBatchItems caps items passed to bulk collection writes or deletes.
	MaxCollectionBatchItems = 500
)

// HashField represents one field/value pair returned by paginated HSCAN.
type HashField struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// HashScanResult holds one page of HSCAN results plus total HLEN.
type HashScanResult struct {
	Key    string      `json:"key"`
	Length int64       `json:"length"`
	Cursor uint64      `json:"cursor"`
	Fields []HashField `json:"fields"`
}

// ListItem represents one indexed element returned by LRANGE.
type ListItem struct {
	Index int64  `json:"index"`
	Value string `json:"value"`
}

// ListRangeResult holds one page of LRANGE results plus total LLEN.
type ListRangeResult struct {
	Key    string     `json:"key"`
	Length int64      `json:"length"`
	Start  int64      `json:"start"`
	Stop   int64      `json:"stop"`
	Items  []ListItem `json:"items"`
}

// SetScanResult holds one page of SSCAN results plus total SCARD.
type SetScanResult struct {
	Key     string   `json:"key"`
	Length  int64    `json:"length"`
	Cursor  uint64   `json:"cursor"`
	Members []string `json:"members"`
}

// ZSetMember represents one ranked member/score pair returned by ZRANGE WITHSCORES.
type ZSetMember struct {
	Rank   int64   `json:"rank"`
	Member string  `json:"member"`
	Score  float64 `json:"score"`
}

// ZSetRangeResult holds one page of ZRANGE WITHSCORES results plus total ZCARD.
type ZSetRangeResult struct {
	Key     string       `json:"key"`
	Length  int64        `json:"length"`
	Start   int64        `json:"start"`
	Stop    int64        `json:"stop"`
	Members []ZSetMember `json:"members"`
}

func normalizeCollectionPage(count int64) int64 {
	if count <= 0 {
		return DefaultCollectionPageSize
	}
	if count > MaxCollectionPageSize {
		return MaxCollectionPageSize
	}
	return count
}

func normalizeRangeBounds(start, stop int64) (int64, int64) {
	if start < 0 {
		start = 0
	}
	if stop < start {
		stop = start + DefaultCollectionPageSize - 1
	}
	if stop-start+1 > MaxCollectionPageSize {
		stop = start + MaxCollectionPageSize - 1
	}
	return start, stop
}

func validateCollectionWrite(conn store.DBConnection, key, op string, safeMode bool) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("key is required")
	}
	return ValidateCommand(op, conn.ReadOnly, safeMode)
}

func stringsToAny(items []string) []any {
	args := make([]any, len(items))
	for i, item := range items {
		args[i] = item
	}
	return args
}

// HashScan runs cursor-based HSCAN plus HLEN for a Redis hash key.
func (c *Client) HashScan(conn store.DBConnection, password, key string, cursor uint64, match string, count int64) (HashScanResult, error) {
	if strings.TrimSpace(key) == "" {
		return HashScanResult{}, fmt.Errorf("hash key is required")
	}
	if err := ValidateCommand("HSCAN", conn.ReadOnly, true); err != nil {
		return HashScanResult{}, err
	}
	match = strings.TrimSpace(match)
	if match == "" {
		match = "*"
	}
	count = normalizeCollectionPage(count)

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return HashScanResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	length, err := rc.HLen(ctx, key).Result()
	if err != nil {
		return HashScanResult{}, err
	}
	raw, nextCursor, err := rc.HScan(ctx, key, cursor, match, count).Result()
	if err != nil {
		return HashScanResult{}, err
	}
	fields := make([]HashField, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		fields = append(fields, HashField{
			Field: raw[i],
			Value: truncateRedisText(raw[i+1], maxRedisStringBytes),
		})
	}
	return HashScanResult{
		Key:    key,
		Length: length,
		Cursor: nextCursor,
		Fields: fields,
	}, nil
}

// HashSet sets or updates one field in a Redis hash via HSET.
func (c *Client) HashSet(conn store.DBConnection, password, key, field, value string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "HSET", safeMode); err != nil {
		return 0, err
	}
	if field == "" {
		return 0, fmt.Errorf("hash field name is required")
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.HSet(ctx, key, field, value).Result()
}

// HashDel removes one or more fields from a Redis hash via HDEL.
func (c *Client) HashDel(conn store.DBConnection, password, key string, fields []string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "HDEL", safeMode); err != nil {
		return 0, err
	}
	if len(fields) == 0 {
		return 0, fmt.Errorf("at least one hash field is required")
	}
	if len(fields) > MaxCollectionBatchItems {
		return 0, fmt.Errorf("too many hash fields (%d; max %d)", len(fields), MaxCollectionBatchItems)
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.HDel(ctx, key, fields...).Result()
}

// ListRange fetches a bounded page of list items via LRANGE plus LLEN.
func (c *Client) ListRange(conn store.DBConnection, password, key string, start, stop int64) (ListRangeResult, error) {
	if strings.TrimSpace(key) == "" {
		return ListRangeResult{}, fmt.Errorf("list key is required")
	}
	if err := ValidateCommand("LRANGE", conn.ReadOnly, true); err != nil {
		return ListRangeResult{}, err
	}
	start, stop = normalizeRangeBounds(start, stop)

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return ListRangeResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	length, err := rc.LLen(ctx, key).Result()
	if err != nil {
		return ListRangeResult{}, err
	}
	raw, err := rc.LRange(ctx, key, start, stop).Result()
	if err != nil {
		return ListRangeResult{}, err
	}
	items := make([]ListItem, 0, len(raw))
	for i, val := range raw {
		items = append(items, ListItem{
			Index: start + int64(i),
			Value: truncateRedisText(val, maxRedisStringBytes),
		})
	}
	return ListRangeResult{
		Key:    key,
		Length: length,
		Start:  start,
		Stop:   stop,
		Items:  items,
	}, nil
}

// ListPush prepends (LPUSH) or appends (RPUSH) values to a Redis list.
func (c *Client) ListPush(conn store.DBConnection, password, key string, values []string, left, safeMode bool) (int64, error) {
	op := "RPUSH"
	if left {
		op = "LPUSH"
	}
	if err := validateCollectionWrite(conn, key, op, safeMode); err != nil {
		return 0, err
	}
	if len(values) == 0 {
		return 0, fmt.Errorf("at least one list value is required")
	}
	if len(values) > MaxCollectionBatchItems {
		return 0, fmt.Errorf("too many list values (%d; max %d)", len(values), MaxCollectionBatchItems)
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	args := stringsToAny(values)
	if left {
		return rc.LPush(ctx, key, args...).Result()
	}
	return rc.RPush(ctx, key, args...).Result()
}

// ListSet replaces the element at index in a Redis list via LSET.
func (c *Client) ListSet(conn store.DBConnection, password, key string, index int64, value string, safeMode bool) error {
	if err := validateCollectionWrite(conn, key, "LSET", safeMode); err != nil {
		return err
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.LSet(ctx, key, index, value).Err()
}

// ListRem removes occurrences of value from a Redis list via LREM.
func (c *Client) ListRem(conn store.DBConnection, password, key string, count int64, value string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "LREM", safeMode); err != nil {
		return 0, err
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.LRem(ctx, key, count, value).Result()
}

// SetScan runs cursor-based SSCAN plus SCARD for a Redis set key.
func (c *Client) SetScan(conn store.DBConnection, password, key string, cursor uint64, match string, count int64) (SetScanResult, error) {
	if strings.TrimSpace(key) == "" {
		return SetScanResult{}, fmt.Errorf("set key is required")
	}
	if err := ValidateCommand("SSCAN", conn.ReadOnly, true); err != nil {
		return SetScanResult{}, err
	}
	match = strings.TrimSpace(match)
	if match == "" {
		match = "*"
	}
	count = normalizeCollectionPage(count)

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return SetScanResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	length, err := rc.SCard(ctx, key).Result()
	if err != nil {
		return SetScanResult{}, err
	}
	raw, nextCursor, err := rc.SScan(ctx, key, cursor, match, count).Result()
	if err != nil {
		return SetScanResult{}, err
	}
	members := make([]string, 0, len(raw))
	for _, member := range raw {
		members = append(members, truncateRedisText(member, maxRedisStringBytes))
	}
	return SetScanResult{
		Key:     key,
		Length:  length,
		Cursor:  nextCursor,
		Members: members,
	}, nil
}

// SetAdd adds one or more members to a Redis set via SADD.
func (c *Client) SetAdd(conn store.DBConnection, password, key string, members []string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "SADD", safeMode); err != nil {
		return 0, err
	}
	if len(members) == 0 {
		return 0, fmt.Errorf("at least one set member is required")
	}
	if len(members) > MaxCollectionBatchItems {
		return 0, fmt.Errorf("too many set members (%d; max %d)", len(members), MaxCollectionBatchItems)
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.SAdd(ctx, key, stringsToAny(members)...).Result()
}

// SetRem removes one or more members from a Redis set via SREM.
func (c *Client) SetRem(conn store.DBConnection, password, key string, members []string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "SREM", safeMode); err != nil {
		return 0, err
	}
	if len(members) == 0 {
		return 0, fmt.Errorf("at least one set member is required")
	}
	if len(members) > MaxCollectionBatchItems {
		return 0, fmt.Errorf("too many set members (%d; max %d)", len(members), MaxCollectionBatchItems)
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.SRem(ctx, key, stringsToAny(members)...).Result()
}

// ZSetRange fetches a bounded page of sorted-set members with scores via ZRANGE WITHSCORES plus ZCARD.
func (c *Client) ZSetRange(conn store.DBConnection, password, key string, start, stop int64) (ZSetRangeResult, error) {
	if strings.TrimSpace(key) == "" {
		return ZSetRangeResult{}, fmt.Errorf("sorted set key is required")
	}
	if err := ValidateCommand("ZRANGE", conn.ReadOnly, true); err != nil {
		return ZSetRangeResult{}, err
	}
	start, stop = normalizeRangeBounds(start, stop)

	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return ZSetRangeResult{}, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	length, err := rc.ZCard(ctx, key).Result()
	if err != nil {
		return ZSetRangeResult{}, err
	}
	raw, err := rc.ZRangeWithScores(ctx, key, start, stop).Result()
	if err != nil {
		return ZSetRangeResult{}, err
	}
	members := make([]ZSetMember, 0, len(raw))
	for i, z := range raw {
		members = append(members, ZSetMember{
			Rank:   start + int64(i),
			Member: truncateRedisText(fmt.Sprint(z.Member), maxRedisStringBytes),
			Score:  z.Score,
		})
	}
	return ZSetRangeResult{
		Key:     key,
		Length:  length,
		Start:   start,
		Stop:    stop,
		Members: members,
	}, nil
}

// ZSetAdd adds or updates one member's score in a Redis sorted set via ZADD.
func (c *Client) ZSetAdd(conn store.DBConnection, password, key string, score float64, member string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "ZADD", safeMode); err != nil {
		return 0, err
	}
	if math.IsNaN(score) || math.IsInf(score, 0) {
		return 0, fmt.Errorf("sorted set score must be a finite number")
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.ZAdd(ctx, key, redis.Z{Score: score, Member: member}).Result()
}

// ZSetRem removes one or more members from a Redis sorted set via ZREM.
func (c *Client) ZSetRem(conn store.DBConnection, password, key string, members []string, safeMode bool) (int64, error) {
	if err := validateCollectionWrite(conn, key, "ZREM", safeMode); err != nil {
		return 0, err
	}
	if len(members) == 0 {
		return 0, fmt.Errorf("at least one sorted set member is required")
	}
	if len(members) > MaxCollectionBatchItems {
		return 0, fmt.Errorf("too many sorted set members (%d; max %d)", len(members), MaxCollectionBatchItems)
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	return rc.ZRem(ctx, key, stringsToAny(members)...).Result()
}
