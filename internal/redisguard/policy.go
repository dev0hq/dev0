// Package redisguard provides zero-dependency Redis command tokenization and
// Safe Mode / read-only policy validation shared by internal/redisx and cmd/dev0d.
package redisguard

import (
	"fmt"
	"strings"
)

var safeModeBlockedCommands = map[string]bool{
	"EVAL":           true,
	"EVALSHA":        true,
	"FUNCTION":       true,
	"FCALL":          true,
	"SCRIPT":         true,
	"MODULE":         true,
	"CONFIG":         true,
	"SLAVEOF":        true,
	"REPLICAOF":      true,
	"ACL":            true,
	"SWAPDB":         true,
	"RESTORE":        true,
	"MIGRATE":        true,
	"SAVE":           true,
	"BGSAVE":         true,
	"BGREWRITEAOF":   true,
	"CLIENT":         true,
	"CLUSTER":        true,
	"FAILOVER":       true,
	"MONITOR":        true,
	"KEYS":           true,
	"DEBUG":          true,
	"SHUTDOWN":       true,
	"FLUSHDB":        true,
	"FLUSHALL":       true,
	"MULTI":          true,
	"SELECT":         true,
	"SUBSCRIBE":      true,
	"PSUBSCRIBE":     true,
	"SSUBSCRIBE":     true,
	"PSYNC":          true,
	"SYNC":           true,
	"RESTORE-ASKING": true,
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
	"XPENDING":         true,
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

// ValidateArgs blocks destructive Redis commands under Safe Mode and enforces a strict allowlist when read-only.
func ValidateArgs(args []string, readOnly, safeMode bool) error {
	if len(args) == 0 {
		return fmt.Errorf("command is empty")
	}
	op := strings.ToUpper(args[0])
	if safeMode && safeModeBlockedCommands[op] {
		return fmt.Errorf("blocked by Safe Mode: %s is disabled (use SCAN instead of KEYS)", op)
	}
	if readOnly && !readOnlyAllowedCommands[op] {
		return fmt.Errorf("blocked by read-only lock: %s is not in the read-only command allowlist", op)
	}
	if readOnly && len(args) > 1 {
		sub := strings.ToUpper(args[1])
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

// ValidateCommand tokenizes commandLine and validates it against Safe Mode and read-only policies.
func ValidateCommand(commandLine string, readOnly, safeMode bool) error {
	parts, err := TokenizeCommand(strings.TrimSpace(commandLine))
	if err != nil {
		return err
	}
	return ValidateArgs(parts, readOnly, safeMode)
}
