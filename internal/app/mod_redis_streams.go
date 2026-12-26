package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

const maxRedisConsoleHistoryEntries = 200

// RedisConsoleHistoryEntry represents one persisted, redacted Redis console command.
type RedisConsoleHistoryEntry struct {
	ID           int64  `json:"id"`
	ConnectionID string `json:"connectionId"`
	Command      string `json:"command"`
	OK           bool   `json:"ok"`
	ExecutedAt   string `json:"executedAt"`
}

// EnsureRedisConsoleHistoryTable idempotently creates redis_console_history via module_migrations v2.
func EnsureRedisConsoleHistoryTable(db *store.DB) error {
	if db == nil || db.SQL() == nil {
		return nil
	}
	return db.ApplyModuleMigrations("redis", []store.Migration{
		{
			Version: 2,
			DDL: `CREATE TABLE IF NOT EXISTS redis_console_history (
				id INTEGER PRIMARY KEY AUTOINCREMENT,
				connection_id TEXT NOT NULL,
				command_text TEXT NOT NULL,
				ok INTEGER NOT NULL DEFAULT 1,
				executed_at TEXT NOT NULL
			);
			CREATE INDEX IF NOT EXISTS idx_redis_console_history_conn_id
				ON redis_console_history (connection_id, id DESC);`,
		},
	})
}

func isSensitiveRedisArgKey(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, kw := range []string{"password", "passwd", "secret", "token", "api_key", "apikey", "auth", "credential", "cookie"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// redactRedisCommand strips credentials from AUTH, HELLO AUTH, CONFIG SET *pass*, and secret SET/HSET args.
func redactRedisCommand(commandLine string) string {
	trimmed := strings.TrimSpace(commandLine)
	if trimmed == "" {
		return ""
	}
	args, err := redisx.TokenizeCommand(trimmed)
	if err != nil || len(args) == 0 {
		return store.Redact(trimmed)
	}
	cmd := strings.ToUpper(args[0])
	switch cmd {
	case "AUTH":
		for i := 1; i < len(args); i++ {
			args[i] = "[REDACTED]"
		}
	case "HELLO":
		for i := 1; i < len(args); i++ {
			if strings.EqualFold(args[i], "AUTH") {
				if i+1 < len(args) {
					args[i+1] = "[REDACTED]"
				}
				if i+2 < len(args) {
					args[i+2] = "[REDACTED]"
				}
				break
			}
		}
	case "CONFIG":
		if len(args) >= 4 && strings.EqualFold(args[1], "SET") && isSensitiveRedisArgKey(args[2]) {
			args[3] = "[REDACTED]"
		}
	case "SET", "SETNX":
		if len(args) >= 3 && isSensitiveRedisArgKey(args[1]) {
			args[2] = "[REDACTED]"
		}
	case "SETEX", "PSETEX":
		if len(args) >= 4 && isSensitiveRedisArgKey(args[1]) {
			args[3] = "[REDACTED]"
		}
	case "HSET":
		for i := 2; i+1 < len(args); i += 2 {
			if isSensitiveRedisArgKey(args[1]) || isSensitiveRedisArgKey(args[i]) {
				args[i+1] = "[REDACTED]"
			}
		}
	default:
		return store.Redact(trimmed)
	}
	rebuilt := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t\r\n\"'") {
			rebuilt[i] = fmt.Sprintf("%q", a)
		} else {
			rebuilt[i] = a
		}
	}
	return store.Redact(strings.Join(rebuilt, " "))
}

func (m *RedisModule) recordConsoleHistory(deps Deps, connID, commandLine string, ok bool) {
	if deps.DB == nil || deps.DB.SQL() == nil {
		return
	}
	cid := strings.TrimSpace(connID)
	redacted := redactRedisCommand(commandLine)
	if cid == "" || redacted == "" {
		return
	}
	okInt := 0
	if ok {
		okInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := deps.DB.SQL().Exec(
		`INSERT INTO redis_console_history (connection_id, command_text, ok, executed_at) VALUES (?, ?, ?, ?)`,
		cid, redacted, okInt, now,
	)
	if err != nil {
		return
	}
	_, _ = deps.DB.SQL().Exec(
		`DELETE FROM redis_console_history
		 WHERE connection_id = ?
		   AND id NOT IN (SELECT id FROM redis_console_history WHERE connection_id = ? ORDER BY id DESC LIMIT ?)`,
		cid, cid, maxRedisConsoleHistoryEntries,
	)
}

// RedisStreamRevRange reads newest-first entries from a Redis stream via XREVRANGE.
func (api *RedisAPI) RedisStreamRevRange(connID, key, start, end string, count int64) (redisx.StreamRangeResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.StreamRangeResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.StreamRangeResult{}, err
	}
	return client.StreamRevRange(c, pw, key, start, end, count)
}

// RedisStreamTrim trims a Redis stream via XTRIM MAXLEN [~] maxLen, guarding read-only and production connections.
func (api *RedisAPI) RedisStreamTrim(connID, key string, maxLen int64, approx, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if err := checkRedisProdConfirm(c, confirmProd, "stream trim"); err != nil {
		return 0, err
	}
	return client.StreamTrim(c, pw, key, maxLen, approx, safeMode)
}

// RedisStreamInfoGroups returns consumer group metadata via XINFO GROUPS.
func (api *RedisAPI) RedisStreamInfoGroups(connID, key string) ([]redisx.StreamGroupInfo, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	return client.StreamInfoGroups(c, pw, key)
}

// RedisStreamPending returns pending entry details via XPENDING for a stream consumer group.
func (api *RedisAPI) RedisStreamPending(connID, key, group string, count int64) ([]redisx.StreamPendingEntry, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	return client.StreamPending(c, pw, key, group, count)
}

// RedisStreamAck acknowledges pending stream entries via XACK, honoring Safe Mode and confirmProd.
func (api *RedisAPI) RedisStreamAck(connID, key, group string, ids []string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if err := checkRedisProdConfirm(c, confirmProd, "XACK"); err != nil {
		return 0, err
	}
	return client.StreamAck(c, pw, key, group, ids, safeMode)
}

// RedisPublish publishes a message to a Redis Pub/Sub channel, honoring ReadOnly and confirmProd.
func (api *RedisAPI) RedisPublish(connID, channel, payload string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	safeMode := deps.Config().SafeModeDefault
	if err := checkRedisProdConfirm(c, confirmProd, "PUBLISH"); err != nil {
		return 0, err
	}
	return client.Publish(c, pw, channel, payload, safeMode)
}

// RedisConsoleHistory returns up to 200 recent redacted console commands for connID (newest first).
func (api *RedisAPI) RedisConsoleHistory(connID string, limit int) ([]RedisConsoleHistoryEntry, error) {
	_, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return []RedisConsoleHistoryEntry{}, nil
	}
	cid := strings.TrimSpace(connID)
	if cid == "" {
		return []RedisConsoleHistoryEntry{}, nil
	}
	if limit <= 0 || limit > maxRedisConsoleHistoryEntries {
		limit = maxRedisConsoleHistoryEntries
	}
	rows, err := deps.DB.SQL().Query(
		`SELECT id, connection_id, command_text, ok, executed_at
		 FROM redis_console_history
		 WHERE connection_id = ?
		 ORDER BY id DESC
		 LIMIT ?`,
		cid, limit,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]RedisConsoleHistoryEntry, 0)
	for rows.Next() {
		var e RedisConsoleHistoryEntry
		var okInt int
		if err := rows.Scan(&e.ID, &e.ConnectionID, &e.Command, &okInt, &e.ExecutedAt); err != nil {
			return nil, err
		}
		e.OK = okInt != 0
		out = append(out, e)
	}
	return out, rows.Err()
}

// ClearRedisConsoleHistory removes persisted console history for connID.
func (api *RedisAPI) ClearRedisConsoleHistory(connID string) error {
	_, deps, err := api.m.state()
	if err != nil {
		return err
	}
	if deps.DB == nil || deps.DB.SQL() == nil {
		return nil
	}
	cid := strings.TrimSpace(connID)
	if cid == "" {
		return nil
	}
	_, err = deps.DB.SQL().Exec(`DELETE FROM redis_console_history WHERE connection_id = ?`, cid)
	return err
}

// RedisStreamGroupCreate creates a Redis stream consumer group via XGROUP CREATE [MKSTREAM],
// gated by Safe Mode and unified db.IsProdEnv confirmProd.
func (api *RedisAPI) RedisStreamGroupCreate(connID, key, group, startID string, mkStream, confirmProd bool) error {
	client, deps, err := api.m.state()
	if err != nil {
		return err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "XGROUP CREATE"); err != nil {
		return err
	}
	return client.StreamGroupCreate(c, pw, key, group, startID, mkStream, deps.Config().SafeModeDefault)
}

// RedisStreamGroupDestroy removes a Redis stream consumer group via XGROUP DESTROY,
// gated by Safe Mode and unified db.IsProdEnv confirmProd.
func (api *RedisAPI) RedisStreamGroupDestroy(connID, key, group string, confirmProd bool) (int64, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return 0, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return 0, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "XGROUP DESTROY"); err != nil {
		return 0, err
	}
	return client.StreamGroupDestroy(c, pw, key, group, deps.Config().SafeModeDefault)
}

// RedisStreamClaim claims pending stream entries for consumer via XCLAIM,
// gated by Safe Mode and unified db.IsProdEnv confirmProd.
func (api *RedisAPI) RedisStreamClaim(connID, key, group, consumer string, minIdleMs int64, ids []string, confirmProd bool) ([]redisx.StreamEntry, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "XCLAIM"); err != nil {
		return nil, err
	}
	return client.StreamClaim(c, pw, key, group, consumer, minIdleMs, ids, deps.Config().SafeModeDefault)
}

// RedisStreamAutoClaim reclaims idle pending entries via XAUTOCLAIM,
// gated by Safe Mode and unified db.IsProdEnv confirmProd.
func (api *RedisAPI) RedisStreamAutoClaim(connID, key, group, consumer string, minIdleMs int64, start string, count int64, confirmProd bool) (redisx.StreamAutoClaimResult, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return redisx.StreamAutoClaimResult{}, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return redisx.StreamAutoClaimResult{}, err
	}
	if err := checkRedisProdConfirm(c, confirmProd, "XAUTOCLAIM"); err != nil {
		return redisx.StreamAutoClaimResult{}, err
	}
	return client.StreamAutoClaim(c, pw, key, group, consumer, minIdleMs, start, count, deps.Config().SafeModeDefault)
}

// RedisStreamLagAlerts evaluates consumer group lag/pending counts against threshold (default 100).
func (api *RedisAPI) RedisStreamLagAlerts(connID, key string, threshold int64) ([]redisx.StreamLagAlert, error) {
	client, deps, err := api.m.state()
	if err != nil {
		return nil, err
	}
	c, pw, err := api.m.resolveConn(deps, connID)
	if err != nil {
		return nil, err
	}
	groups, err := client.StreamInfoGroups(c, pw, key)
	if err != nil {
		return nil, err
	}
	return redisx.EvaluateStreamLagAlerts(groups, threshold), nil
}
