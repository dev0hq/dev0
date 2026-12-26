package redisx

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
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
	Keys       []KeyInfo `json:"keys"`
	Cursor     uint64    `json:"cursor"`
	NextCursor string    `json:"nextCursor,omitempty"`
}

// TestResult summarizes a live Redis connection test (PING + topology + DBSIZE + modules).
type TestResult struct {
	Mode      string       `json:"mode"`
	Version   string       `json:"version"`
	DBSize    int64        `json:"dbSize"`
	LatencyMs int64        `json:"latencyMs"`
	Shards    int          `json:"shards,omitempty"`
	Protocol  int          `json:"protocol,omitempty"`
	Modules   []ModuleInfo `json:"modules,omitempty"`
	HasJSON   bool         `json:"hasJson,omitempty"`
	HasSearch bool         `json:"hasSearch,omitempty"`
}

// KeyspaceDB summarizes key counts reported by INFO keyspace for one logical DB.
type KeyspaceDB struct {
	DB      int   `json:"db"`
	Keys    int64 `json:"keys"`
	Expires int64 `json:"expires"`
	AvgTTL  int64 `json:"avgTtl"`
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

func allLoopbackHosts(addrs []string) bool {
	if len(addrs) == 0 {
		return false
	}
	for _, addr := range addrs {
		if !isLoopbackHost(splitHostOrRaw(addr)) {
			return false
		}
	}
	return true
}

func resolveRedisTLS(conn store.DBConnection, host string, multiHost bool) *tls.Config {
	addrs := []string{host}
	if multiHost {
		addrs = append(addrs, "non-loopback.invalid")
	}
	return resolveRedisTLSForAddrs(conn, addrs)
}

func resolveRedisTLSForAddrs(conn store.DBConnection, addrs []string) *tls.Config {
	mode := strings.ToLower(strings.TrimSpace(conn.TLSMode))
	if mode == "disable" {
		return nil
	}
	multiHost := len(addrs) > 1
	if mode == "" && (conn.SSHHostID != "" || allLoopbackHosts(addrs)) {
		return nil
	}
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
	if !multiHost && len(addrs) == 1 {
		cfg.ServerName = splitHostOrRaw(addrs[0])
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

	proto := 2
	if conn.Protocol == 3 {
		proto = 3
	}
	opts := &redis.UniversalOptions{
		Addrs:           addrs,
		MasterName:      masterName,
		Username:        strings.TrimSpace(conn.Username),
		Password:        password,
		DB:              dbIndex,
		Protocol:        proto,
		PoolSize:        2,
		ConnMaxIdleTime: redisPoolIdleTTL,
		DialTimeout:     6 * time.Second,
		ReadTimeout:     6 * time.Second,
		WriteTimeout:    6 * time.Second,
		TLSConfig:       resolveRedisTLSForAddrs(conn, addrs),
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
	proto := 2
	if conn.Protocol == 3 {
		proto = 3
	}
	writeField(strconv.Itoa(proto))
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
