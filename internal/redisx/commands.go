package redisx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/redisguard"
	"github.com/dev0hq/dev0/internal/store"
)

// TokenizeCommand splits a Redis CLI command line supporting single/double quotes and backslash escapes.
func TokenizeCommand(commandLine string) ([]string, error) {
	return redisguard.TokenizeCommand(commandLine)
}

// ValidateCommand blocks destructive Redis commands under Safe Mode and enforces a strict allowlist when read-only.
func ValidateCommand(commandLine string, readOnly, safeMode bool) error {
	return redisguard.ValidateCommand(commandLine, readOnly, safeMode)
}

// Scan lists keys matching pattern using non-blocking cursor SCAN.
func (c *Client) Scan(conn store.DBConnection, password, pattern string, cursor uint64, count int64) (ScanResult, error) {
	return c.ScanWithToken(conn, password, pattern, strconv.FormatUint(cursor, 10), count)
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
