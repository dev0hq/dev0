package redisx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

var safeModeBlockedCommands = map[string]bool{
	"EVAL":         true,
	"EVALSHA":      true,
	"FUNCTION":     true,
	"FCALL":        true,
	"SCRIPT":       true,
	"MODULE":       true,
	"CONFIG":       true,
	"SLAVEOF":      true,
	"REPLICAOF":    true,
	"ACL":          true,
	"SWAPDB":       true,
	"RESTORE":      true,
	"MIGRATE":      true,
	"SAVE":         true,
	"BGSAVE":       true,
	"BGREWRITEAOF": true,
	"CLIENT":       true,
	"CLUSTER":      true,
	"FAILOVER":     true,
	"MONITOR":      true,
	"KEYS":         true,
	"DEBUG":        true,
	"SHUTDOWN":     true,
	"FLUSHDB":      true,
	"FLUSHALL":     true,
}

var readOnlyAllowedCommands = map[string]bool{
	"GET":              true,
	"MGET":             true,
	"EXISTS":           true,
	"TYPE":             true,
	"TTL":              true,
	"PTTL":             true,
	"STRLEN":           true,
	"GETRANGE":         true,
	"SUBSTR":           true,
	"HGET":             true,
	"HMGET":            true,
	"HGETALL":          true,
	"HKEYS":            true,
	"HVALS":            true,
	"HLEN":             true,
	"HEXISTS":          true,
	"HSTRLEN":          true,
	"LLEN":             true,
	"LRANGE":           true,
	"LINDEX":           true,
	"SCARD":            true,
	"SMEMBERS":         true,
	"SISMEMBER":        true,
	"SMISMEMBER":       true,
	"ZCARD":            true,
	"ZRANGE":           true,
	"ZREVRANGE":        true,
	"ZRANGEBYSCORE":    true,
	"ZSCORE":           true,
	"ZCOUNT":           true,
	"ZRANK":            true,
	"ZREVRANK":         true,
	"SCAN":             true,
	"HSCAN":            true,
	"SSCAN":            true,
	"ZSCAN":            true,
	"DBSIZE":           true,
	"INFO":             true,
	"PING":             true,
	"TIME":             true,
	"OBJECT":           true,
	"ECHO":             true,
	"COMMAND":          true,
	"PFCOUNT":          true,
	"GEOPOS":           true,
	"GEODIST":          true,
	"XLEN":             true,
	"XRANGE":           true,
	"XREVRANGE":        true,
	"XINFO":            true,
	"XREAD":            true,
	"BITCOUNT":         true,
	"BITPOS":           true,
	"GETBIT":           true,
	"GEOHASH":          true,
	"GEOSEARCH":        true,
	"ZLEXCOUNT":        true,
	"ZRANGEBYLEX":      true,
	"ZREVRANGEBYSCORE": true,
	"ZREVRANGEBYLEX":   true,
	"ZMSCORE":          true,
	"HRANDFIELD":       true,
	"SRANDMEMBER":      true,
	"RANDOMKEY":        true,
	"MEMORY":           true,
	"SLOWLOG":          true,
	"LATENCY":          true,
}

// TokenizeCommand splits a Redis CLI command line supporting single/double quotes and backslash escapes.
func TokenizeCommand(commandLine string) ([]string, error) {
	var (
		args  []string
		cur   strings.Builder
		quote byte
		inTok bool
	)
	for i := 0; i < len(commandLine); i++ {
		ch := commandLine[i]
		if quote != 0 {
			if ch == '\\' && quote == '"' && i+1 < len(commandLine) {
				i++
				switch commandLine[i] {
				case 'n':
					cur.WriteByte('\n')
				case 'r':
					cur.WriteByte('\r')
				case 't':
					cur.WriteByte('\t')
				default:
					cur.WriteByte(commandLine[i])
				}
				continue
			}
			if ch == quote {
				quote = 0
				continue
			}
			cur.WriteByte(ch)
			continue
		}
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			if inTok {
				args = append(args, cur.String())
				cur.Reset()
				inTok = false
			}
			continue
		}
		if ch == '\'' || ch == '"' {
			quote = ch
			inTok = true
			continue
		}
		if ch == '\\' && i+1 < len(commandLine) {
			i++
			cur.WriteByte(commandLine[i])
			inTok = true
			continue
		}
		cur.WriteByte(ch)
		inTok = true
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quoted argument")
	}
	if inTok {
		args = append(args, cur.String())
	}
	return args, nil
}

// ValidateCommand blocks destructive Redis commands under Safe Mode and enforces a strict allowlist when read-only.
func ValidateCommand(commandLine string, readOnly, safeMode bool) error {
	parts, err := TokenizeCommand(strings.TrimSpace(commandLine))
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return fmt.Errorf("command is empty")
	}
	op := strings.ToUpper(parts[0])
	if safeMode && safeModeBlockedCommands[op] {
		return fmt.Errorf("blocked by Safe Mode: %s is disabled (use SCAN instead of KEYS)", op)
	}
	if readOnly && !readOnlyAllowedCommands[op] {
		return fmt.Errorf("blocked by read-only lock: %s is not in the read-only command allowlist", op)
	}
	if readOnly && len(parts) > 1 {
		sub := strings.ToUpper(parts[1])
		switch op {
		case "SLOWLOG":
			if sub != "GET" && sub != "LEN" {
				return fmt.Errorf("blocked by read-only lock: SLOWLOG %s is not permitted", sub)
			}
		case "MEMORY":
			if sub != "USAGE" && sub != "STATS" && sub != "DOCTOR" && sub != "HELP" {
				return fmt.Errorf("blocked by read-only lock: MEMORY %s is not permitted", sub)
			}
		case "LATENCY":
			if sub != "LATEST" && sub != "HISTORY" && sub != "GRAPH" && sub != "DOCTOR" && sub != "HELP" {
				return fmt.Errorf("blocked by read-only lock: LATENCY %s is not permitted", sub)
			}
		}
	}
	return nil
}

// Scan lists keys matching pattern using non-blocking cursor SCAN.
func (c *Client) Scan(conn store.DBConnection, password, pattern string, cursor uint64, count int64) (ScanResult, error) {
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

	keys, next, err := rc.Scan(ctx, cursor, pattern, count).Result()
	if err != nil {
		return ScanResult{}, err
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
	return ScanResult{Keys: out, Cursor: next}, nil
}

func truncateRedisText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n... [truncated]"
}

func formatRedisJSON(v any, truncatedNote string) string {
	raw, err := json.Marshal(v)
	if err != nil {
		out := truncateRedisText(fmt.Sprint(v), maxRedisOutputBytes)
		if truncatedNote != "" {
			return out + truncatedNote
		}
		return out
	}
	var out string
	if len(raw) <= maxRedisPrettyBytes {
		var pretty bytes.Buffer
		if json.Indent(&pretty, raw, "", "  ") == nil {
			out = pretty.String()
		} else {
			out = string(raw)
		}
	} else {
		out = string(raw)
	}
	out = truncateRedisText(out, maxRedisOutputBytes)
	if truncatedNote != "" && !strings.HasSuffix(out, "... [truncated]") {
		out += truncatedNote
	}
	return out
}

// GetKey inspects any Redis string, hash, list, set, or zset value cleanly formatted as JSON/text.
func (c *Client) GetKey(conn store.DBConnection, password, key string) (KeyDetail, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return KeyDetail{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	typ, err := rc.Type(ctx, key).Result()
	if err != nil {
		return KeyDetail{}, err
	}
	ttl, _ := rc.PTTL(ctx, key).Result()
	var val string
	switch typ {
	case "string":
		strLen, err := rc.StrLen(ctx, key).Result()
		if err != nil {
			return KeyDetail{}, err
		}
		s, err := rc.GetRange(ctx, key, 0, maxRedisStringBytes-1).Result()
		if err != nil {
			return KeyDetail{}, err
		}
		if strLen > maxRedisStringBytes {
			val = fmt.Sprintf("%s\n... [truncated: %d bytes total]", s, strLen)
		} else if len(s) <= maxRedisPrettyBytes && json.Valid([]byte(s)) {
			var pretty bytes.Buffer
			if json.Indent(&pretty, []byte(s), "", "  ") == nil {
				val = truncateRedisText(pretty.String(), maxRedisOutputBytes)
			} else {
				val = s
			}
		} else {
			val = truncateRedisText(s, maxRedisOutputBytes)
		}
	case "hash":
		var (
			cur       uint64
			truncated bool
		)
		m := make(map[string]string)
		for {
			fields, next, err := rc.HScan(ctx, key, cur, "*", 100).Result()
			if err != nil {
				return KeyDetail{}, err
			}
			for i := 0; i+1 < len(fields); i += 2 {
				if len(m) >= maxRedisScanItems {
					truncated = true
					break
				}
				m[fields[i]] = fields[i+1]
			}
			if truncated || next == 0 {
				if next != 0 {
					truncated = true
				}
				break
			}
			cur = next
		}
		note := ""
		if truncated {
			note = fmt.Sprintf("\n... [truncated: showing first %d fields]", maxRedisScanItems)
		}
		val = formatRedisJSON(m, note)
	case "list":
		l, err := rc.LRange(ctx, key, 0, maxRedisScanItems-1).Result()
		if err != nil {
			return KeyDetail{}, err
		}
		val = formatRedisJSON(l, "")
	case "set":
		var (
			cur       uint64
			truncated bool
		)
		members := make([]string, 0)
		for {
			batch, next, err := rc.SScan(ctx, key, cur, "*", 100).Result()
			if err != nil {
				return KeyDetail{}, err
			}
			for _, member := range batch {
				if len(members) >= maxRedisScanItems {
					truncated = true
					break
				}
				members = append(members, member)
			}
			if truncated || next == 0 {
				if next != 0 {
					truncated = true
				}
				break
			}
			cur = next
		}
		note := ""
		if truncated {
			note = fmt.Sprintf("\n... [truncated: showing first %d members]", maxRedisScanItems)
		}
		val = formatRedisJSON(members, note)
	case "zset":
		z, err := rc.ZRangeWithScores(ctx, key, 0, maxRedisScanItems-1).Result()
		if err != nil {
			return KeyDetail{}, err
		}
		val = formatRedisJSON(z, "")
	case "stream":
		msgs, err := rc.XRangeN(ctx, key, "-", "+", 50).Result()
		if err != nil {
			return KeyDetail{}, err
		}
		entries := convertXMessages(msgs)
		val = formatRedisJSON(entries, "")
	default:
		val = fmt.Sprintf("(%s)", typ)
	}
	return KeyDetail{Key: key, Type: typ, TTLMs: ttl.Milliseconds(), Value: val}, nil
}

// SetKey writes a Redis string value with optional TTL (seconds; <= 0 keeps no expiry).
func (c *Client) SetKey(conn store.DBConnection, password, key, value string, ttlSeconds int64) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("key is required")
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var exp time.Duration
	if ttlSeconds > 0 {
		exp = time.Duration(ttlSeconds) * time.Second
	}
	return rc.Set(ctx, key, value, exp).Err()
}

// DeleteKeys removes one or more Redis keys.
func (c *Client) DeleteKeys(conn store.DBConnection, password string, keys []string) (int64, error) {
	if conn.ReadOnly {
		return 0, fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if len(keys) == 0 {
		return 0, nil
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return 0, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return rc.Del(ctx, keys...).Result()
}

// RenameKey renames a Redis key atomically.
func (c *Client) RenameKey(conn store.DBConnection, password, oldKey, newKey string) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(oldKey) == "" || strings.TrimSpace(newKey) == "" {
		return fmt.Errorf("old and new key names are required")
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return rc.Rename(ctx, oldKey, newKey).Err()
}

// SetTTL updates expiration for key in seconds (<= 0 persists the key permanently).
func (c *Client) SetTTL(conn store.DBConnection, password, key string, ttlSeconds int64) error {
	if conn.ReadOnly {
		return fmt.Errorf("connection %q is read-only", conn.Label)
	}
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("key is required")
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if ttlSeconds <= 0 {
		return rc.Persist(ctx, key).Err()
	}
	return rc.Expire(ctx, key, time.Duration(ttlSeconds)*time.Second).Err()
}

// GetInfo returns Redis INFO output (optionally filtered to a section like "memory" or "keyspace").
func (c *Client) GetInfo(conn store.DBConnection, password, section string) (string, error) {
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	sec := strings.TrimSpace(section)
	if sec == "" {
		return rc.Info(ctx).Result()
	}
	return rc.Info(ctx, sec).Result()
}

// GetSlowLog returns recent Redis SLOWLOG entries.
func (c *Client) GetSlowLog(conn store.DBConnection, password string, limit int64) ([]SlowLogEntry, error) {
	if limit <= 0 || limit > 128 {
		limit = 32
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return nil, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	raw, err := rc.SlowLogGet(ctx, limit).Result()
	if err != nil {
		return nil, err
	}
	out := make([]SlowLogEntry, 0, len(raw))
	for _, entry := range raw {
		out = append(out, SlowLogEntry{
			ID:         entry.ID,
			Time:       entry.Time.UTC().Format(time.RFC3339),
			DurationUs: entry.Duration.Microseconds(),
			Args:       entry.Args,
		})
	}
	return out, nil
}

// Exec runs a safe-mode validated Redis command line.
func (c *Client) Exec(conn store.DBConnection, password, commandLine string, safeMode bool) (string, error) {
	if err := ValidateCommand(commandLine, conn.ReadOnly, safeMode); err != nil {
		return "", err
	}
	parts, err := TokenizeCommand(commandLine)
	if err != nil {
		return "", err
	}
	args := make([]any, len(parts))
	for i, p := range parts {
		args[i] = p
	}
	rc, release, err := c.acquire(conn, password)
	if err != nil {
		return "", err
	}
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	res, err := rc.Do(ctx, args...).Result()
	if err != nil {
		return "", err
	}
	return formatRedisJSON(res, ""), nil
}
