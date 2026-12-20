package redisx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

const (
	maxRedisStringBytes = 64 << 10  // 64 KiB string value read cap
	maxRedisPrettyBytes = 64 << 10  // skip JSON pretty-print above 64 KiB
	maxRedisOutputBytes = 128 << 10 // 128 KiB formatted output cap
	maxRedisScanItems   = 200       // max hash fields / set members loaded
	maxRedisPools       = 16
	redisPoolIdleTTL    = 2 * time.Minute
)

// DialFunc opens a TCP stream (optionally via an in-process SSH tunnel).
type DialFunc func(ctx context.Context, sshHostID, network, addr string) (net.Conn, error)

// KeyInfo describes one Redis key returned by cursor-based SCAN.
type KeyInfo struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	TTLMs int64  `json:"ttlMs"`
}

// KeyDetail holds the typed value and TTL of a selected Redis key.
type KeyDetail struct {
	Key   string `json:"key"`
	Type  string `json:"type"`
	TTLMs int64  `json:"ttlMs"`
	Value string `json:"value"`
}

// ScanResult holds one page of SCAN results (never uses blocking KEYS *).
type ScanResult struct {
	Keys   []KeyInfo `json:"keys"`
	Cursor uint64    `json:"cursor"`
}

// Client wraps go-redis with optional SSH dialing and Safe Mode guards.
type Client struct {
	dial DialFunc
}

// NewClient constructs a Redis explorer service.
func NewClient(dial DialFunc) *Client {
	return &Client{dial: dial}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	return h == "127.0.0.1" || h == "::1" || h == "localhost"
}

// SlowLogEntry represents a single entry returned by Redis SLOWLOG GET.
type SlowLogEntry struct {
	ID         int64    `json:"id"`
	Time       string   `json:"time"`
	DurationUs int64    `json:"durationUs"`
	Args       []string `json:"args"`
}

func resolveRedisTLS(conn store.DBConnection, host string, multiHost bool) *tls.Config {
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	if mode == "disable" {
		return nil
	}
	if mode == "" && !multiHost && (conn.SSHHostID != "" || isLoopbackHost(host)) {
		return nil
	}
	if mode == "" && multiHost && conn.SSHHostID != "" {
		return nil
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if !multiHost {
		cfg.ServerName = host
	}
	switch mode {
	case "require", "skip-verify":
		cfg.InsecureSkipVerify = true
	case "verify-ca":
		// Verify CA chain without requiring SAN/hostname match.
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return fmt.Errorf("server presented no TLS certificates")
			}
			intermediates := x509.NewCertPool()
			for _, cert := range cs.PeerCertificates[1:] {
				intermediates.AddCert(cert)
			}
			_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{
				Intermediates: intermediates,
			})
			return err
		}
	}
	return cfg
}

func normalizeRedisMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "standalone":
		return "standalone"
	case "sentinel":
		return "sentinel"
	case "cluster":
		return "cluster"
	default:
		return strings.ToLower(strings.TrimSpace(mode))
	}
}

func normalizeAddrList(addrs []string) []string {
	out := make([]string, 0, len(addrs))
	seen := make(map[string]bool, len(addrs))
	for _, raw := range addrs {
		a := strings.TrimSpace(raw)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	return out
}

func splitHostOrRaw(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil && h != "" {
		return h
	}
	return strings.Trim(addr, "[]")
}

func buildUniversalOptions(conn store.DBConnection, password string, dial DialFunc) (*redis.UniversalOptions, string, error) {
	mode := normalizeRedisMode(conn.Mode)
	port := conn.Port
	if port <= 0 {
		port = 6379
	}
	host := strings.TrimSpace(conn.Host)
	if host == "" {
		host = "127.0.0.1"
	}

	var (
		addrs      []string
		masterName string
		dbIndex    int
	)
	if rawDB := strings.TrimSpace(conn.DatabaseName); rawDB != "" {
		parsed, err := strconv.Atoi(rawDB)
		if err != nil || parsed < 0 {
			return nil, "", fmt.Errorf("invalid Redis database index %q (must be a non-negative integer)", conn.DatabaseName)
		}
		dbIndex = parsed
	}

	switch mode {
	case "standalone":
		addrs = []string{net.JoinHostPort(host, strconv.Itoa(port))}
	case "sentinel":
		masterName = strings.TrimSpace(conn.MasterName)
		if masterName == "" {
			return nil, "", fmt.Errorf("redis sentinel mode requires masterName")
		}
		addrs = normalizeAddrList(conn.SentinelAddrs)
		if len(addrs) == 0 && conn.Host != "" {
			addrs = []string{net.JoinHostPort(host, strconv.Itoa(port))}
		}
		if len(addrs) == 0 {
			return nil, "", fmt.Errorf("redis sentinel mode requires at least one sentinel address")
		}
	case "cluster":
		addrs = normalizeAddrList(conn.ClusterAddrs)
		if len(addrs) == 0 && conn.Host != "" {
			addrs = []string{net.JoinHostPort(host, strconv.Itoa(port))}
		}
		if len(addrs) == 0 {
			return nil, "", fmt.Errorf("redis cluster mode requires at least one cluster address")
		}
		// ClusterClient does not support SELECT <db>; always use logical DB 0.
		dbIndex = 0
	default:
		return nil, "", fmt.Errorf("unsupported Redis mode %q (expected standalone, sentinel, or cluster)", conn.Mode)
	}

	primaryHost := splitHostOrRaw(addrs[0])
	multiHost := len(addrs) > 1
	opts := &redis.UniversalOptions{
		Addrs:           addrs,
		MasterName:      masterName,
		Username:        strings.TrimSpace(conn.Username),
		Password:        password,
		DB:              dbIndex,
		PoolSize:        2,
		ConnMaxIdleTime: redisPoolIdleTTL,
		DialTimeout:     6 * time.Second,
		ReadTimeout:     6 * time.Second,
		WriteTimeout:    6 * time.Second,
		TLSConfig:       resolveRedisTLS(conn, primaryHost, multiHost),
	}
	if mode == "sentinel" {
		opts.SentinelUsername = strings.TrimSpace(conn.Username)
		opts.SentinelPassword = password
	}
	if conn.SSHHostID != "" && dial != nil {
		sshHostID := conn.SSHHostID
		opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dial(ctx, sshHostID, network, addr)
		}
	}
	return opts, mode, nil
}

type redisPoolKey struct {
	client *Client
	connID string
}

type redisPoolEntry struct {
	configHash string
	rc         redis.UniversalClient
	lastUsed   time.Time
}

var (
	redisPoolMu      sync.Mutex
	redisPools       = make(map[redisPoolKey]*redisPoolEntry)
	redisReaperArmed bool
)

func hashRedisConfig(conn store.DBConnection, password string) string {
	h := sha256.New()
	writeField := func(s string) {
		fmt.Fprintf(h, "%d:%s|", len(s), s)
	}
	writeField(normalizeRedisMode(conn.Mode))
	writeField(strings.TrimSpace(conn.MasterName))
	for _, a := range normalizeAddrList(conn.SentinelAddrs) {
		writeField("s:" + a)
	}
	for _, a := range normalizeAddrList(conn.ClusterAddrs) {
		writeField("c:" + a)
	}
	writeField(conn.Host)
	writeField(strconv.Itoa(conn.Port))
	writeField(strings.TrimSpace(conn.Username))
	writeField(strings.TrimSpace(conn.DatabaseName))
	writeField(conn.SSHHostID)
	writeField(strings.ToLower(strings.TrimSpace(conn.TLSMode)))
	writeField(password)
	return hex.EncodeToString(h.Sum(nil))
}

func armRedisPoolReaperLocked() {
	if redisReaperArmed || len(redisPools) == 0 {
		return
	}
	redisReaperArmed = true
	time.AfterFunc(30*time.Second, reapIdleRedisPools)
}

func reapIdleRedisPools() {
	now := time.Now()
	var stale []redis.UniversalClient
	redisPoolMu.Lock()
	redisReaperArmed = false
	for k, e := range redisPools {
		if now.Sub(e.lastUsed) >= redisPoolIdleTTL {
			stale = append(stale, e.rc)
			delete(redisPools, k)
		}
	}
	armRedisPoolReaperLocked()
	redisPoolMu.Unlock()
	for _, rc := range stale {
		_ = rc.Close()
	}
}

// EvictPool closes and removes any pooled redis.UniversalClient cached for connID.
func EvictPool(connID string) {
	if connID == "" {
		return
	}
	var closed []redis.UniversalClient
	redisPoolMu.Lock()
	for k, e := range redisPools {
		if k.connID == connID {
			closed = append(closed, e.rc)
			delete(redisPools, k)
		}
	}
	redisPoolMu.Unlock()
	for _, rc := range closed {
		_ = rc.Close()
	}
}

// ClosePools closes and removes every pooled redis.UniversalClient across all clients.
func ClosePools() {
	var closed []redis.UniversalClient
	redisPoolMu.Lock()
	for k, e := range redisPools {
		closed = append(closed, e.rc)
		delete(redisPools, k)
	}
	redisPoolMu.Unlock()
	for _, rc := range closed {
		_ = rc.Close()
	}
}

// ClosePools closes all pooled redis.UniversalClient handles created by this Client.
func (c *Client) ClosePools() {
	var closed []redis.UniversalClient
	redisPoolMu.Lock()
	for k, e := range redisPools {
		if k.client == c {
			closed = append(closed, e.rc)
			delete(redisPools, k)
		}
	}
	redisPoolMu.Unlock()
	for _, rc := range closed {
		_ = rc.Close()
	}
}

func (c *Client) acquire(conn store.DBConnection, password string) (redis.UniversalClient, func(), error) {
	if conn.ID == "" {
		rc, err := c.open(conn, password)
		if err != nil {
			return nil, nil, err
		}
		return rc, func() { _ = rc.Close() }, nil
	}

	key := redisPoolKey{client: c, connID: conn.ID}
	cfgHash := hashRedisConfig(conn, password)
	now := time.Now()

	redisPoolMu.Lock()
	if existing, ok := redisPools[key]; ok {
		if existing.configHash == cfgHash {
			existing.lastUsed = now
			rc := existing.rc
			redisPoolMu.Unlock()
			return rc, func() {}, nil
		}
		delete(redisPools, key)
		old := existing.rc
		redisPoolMu.Unlock()
		_ = old.Close()
	} else {
		redisPoolMu.Unlock()
	}

	fresh, err := c.open(conn, password)
	if err != nil {
		return nil, nil, err
	}

	var evicted []redis.UniversalClient
	redisPoolMu.Lock()
	if winner, ok := redisPools[key]; ok && winner.configHash == cfgHash {
		winner.lastUsed = time.Now()
		rc := winner.rc
		redisPoolMu.Unlock()
		_ = fresh.Close()
		return rc, func() {}, nil
	} else if ok {
		evicted = append(evicted, winner.rc)
		delete(redisPools, key)
	}
	for len(redisPools) >= maxRedisPools {
		var (
			oldestKey redisPoolKey
			oldestAt  time.Time
			found     bool
		)
		for k, e := range redisPools {
			if !found || e.lastUsed.Before(oldestAt) {
				oldestKey = k
				oldestAt = e.lastUsed
				found = true
			}
		}
		if !found {
			break
		}
		evicted = append(evicted, redisPools[oldestKey].rc)
		delete(redisPools, oldestKey)
	}
	redisPools[key] = &redisPoolEntry{
		configHash: cfgHash,
		rc:         fresh,
		lastUsed:   time.Now(),
	}
	armRedisPoolReaperLocked()
	redisPoolMu.Unlock()

	for _, rc := range evicted {
		go func(old redis.UniversalClient) { _ = old.Close() }(rc)
	}
	return fresh, func() {}, nil
}

func (c *Client) open(conn store.DBConnection, password string) (redis.UniversalClient, error) {
	opts, mode, err := buildUniversalOptions(conn, password, c.dial)
	if err != nil {
		return nil, err
	}
	if mode == "cluster" && len(opts.Addrs) == 1 {
		// NewUniversalClient treats a 1-address list without MasterName as standalone.
		return redis.NewClusterClient(opts.Cluster()), nil
	}
	return redis.NewUniversalClient(opts), nil
}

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
