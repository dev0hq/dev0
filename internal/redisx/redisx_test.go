package redisx

import (
	"crypto/tls"
	"testing"

	"github.com/dev0hq/dev0/internal/store"

	"github.com/redis/go-redis/v9"
)

func TestValidateCommandBlocksDangerousOps(t *testing.T) {
	for _, cmd := range []string{
		"FLUSHDB", "FLUSHALL", "KEYS *", "SHUTDOWN", "DEBUG SLEEP 1",
		"EVAL 'return 1' 0", "EVALSHA abc 0", "FUNCTION LIST", "FCALL fn 0",
		"SCRIPT FLUSH", "MODULE LOAD x.so", "CONFIG SET dir /tmp",
		"SLAVEOF 1.2.3.4 6379", "REPLICAOF NO ONE", "ACL SETUSER x on",
		"SWAPDB 0 1", "RESTORE k 0 v", "MIGRATE 1.2.3.4 6379 k 0 100",
		"SAVE", "BGSAVE", "BGREWRITEAOF", "CLIENT KILL", "CLUSTER RESET",
		"FAILOVER", "MONITOR",
	} {
		if err := ValidateCommand(cmd, false, true); err == nil {
			t.Fatalf("expected %q blocked by Safe Mode", cmd)
		}
	}
	for _, cmd := range []string{"SET foo bar", "RENAME a b", "APPEND a x", "GETSET a b", "EVAL 'return 1' 0", "UNKNOWNCMD"} {
		if err := ValidateCommand(cmd, true, false); err == nil {
			t.Fatalf("expected %q blocked by read-only allowlist", cmd)
		}
	}
	for _, cmd := range []string{"GET session:1", "HGETALL user:1", "SMEMBERS tags", "SCAN 0", "ZRANGE leaderboard 0 10", "INFO", "PING"} {
		if err := ValidateCommand(cmd, true, true); err != nil {
			t.Fatalf("expected %q allowed: %v", cmd, err)
		}
	}
}

func TestOpenValidatesDBIndexAndTLS(t *testing.T) {
	c := NewClient(nil)
	if _, err := c.open(store.DBConnection{Engine: "redis", Host: "127.0.0.1", DatabaseName: "abc"}, ""); err == nil {
		t.Fatal("expected invalid db index error")
	}
	if _, err := c.open(store.DBConnection{Engine: "redis", Host: "127.0.0.1", DatabaseName: "-1"}, ""); err == nil {
		t.Fatal("expected negative db index error")
	}
	rc, err := c.open(store.DBConnection{Engine: "redis", Host: "redis.example.com", DatabaseName: "2"}, "")
	if err != nil {
		t.Fatalf("expected valid remote redis client: %v", err)
	}
	defer rc.Close()
	standalone, ok := rc.(*redis.Client)
	if !ok {
		t.Fatalf("expected *redis.Client for standalone mode, got %T", rc)
	}
	if standalone.Options().TLSConfig == nil || standalone.Options().TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("expected TLS 1.2+ for non-loopback redis host, got %+v", standalone.Options().TLSConfig)
	}
	rcDisabled, err := c.open(store.DBConnection{Engine: "redis", Host: "redis.example.com", TLSMode: "disable"}, "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	defer rcDisabled.Close()
	if rcDisabled.(*redis.Client).Options().TLSConfig != nil {
		t.Fatalf("expected nil TLSConfig when TLSMode=disable")
	}
	rcSkip, err := c.open(store.DBConnection{Engine: "redis", Host: "redis.example.com", TLSMode: "skip-verify"}, "")
	if err != nil {
		t.Fatalf("unexpected err for skip-verify: %v", err)
	}
	defer rcSkip.Close()
	if tlsCfg := rcSkip.(*redis.Client).Options().TLSConfig; tlsCfg == nil || !tlsCfg.InsecureSkipVerify {
		t.Fatalf("expected InsecureSkipVerify=true for skip-verify, got %+v", tlsCfg)
	}
}

func TestOpenSentinelAndClusterModes(t *testing.T) {
	c := NewClient(nil)
	defer c.ClosePools()

	// Sentinel requires masterName.
	if _, err := c.open(store.DBConnection{
		Engine:        "redis",
		Mode:          "sentinel",
		SentinelAddrs: []string{"127.0.0.1:26379"},
	}, ""); err == nil {
		t.Fatal("expected error when sentinel mode omits masterName")
	}
	sent, err := c.open(store.DBConnection{
		Engine:        "redis",
		Mode:          "sentinel",
		MasterName:    "mymaster",
		SentinelAddrs: []string{"127.0.0.1:26379", "127.0.0.1:26380"},
		DatabaseName:  "1",
		TLSMode:       "disable",
	}, "secret")
	if err != nil {
		t.Fatalf("open sentinel: %v", err)
	}
	_ = sent.Close()

	opts, mode, err := buildUniversalOptions(store.DBConnection{
		Engine:       "redis",
		Mode:         "cluster",
		ClusterAddrs: []string{"node1.example.com:6379", "node2.example.com:6379"},
		DatabaseName: "5",
	}, "", nil)
	if err != nil {
		t.Fatalf("buildUniversalOptions cluster: %v", err)
	}
	if mode != "cluster" || opts.DB != 0 {
		t.Fatalf("expected cluster mode with DB forced to 0, got mode=%s db=%d", mode, opts.DB)
	}
	if opts.TLSConfig == nil || opts.TLSConfig.ServerName != "" {
		t.Fatalf("expected TLS without pinned ServerName for multi-host cluster, got %+v", opts.TLSConfig)
	}
	clSingle, err := c.open(store.DBConnection{
		Engine:       "redis",
		Mode:         "cluster",
		ClusterAddrs: []string{"127.0.0.1:7000"},
		TLSMode:      "disable",
	}, "")
	if err != nil {
		t.Fatalf("open single-seed cluster: %v", err)
	}
	defer clSingle.Close()
	if _, ok := clSingle.(*redis.ClusterClient); !ok {
		t.Fatalf("expected *redis.ClusterClient for single-seed cluster mode, got %T", clSingle)
	}
	if _, err := c.open(store.DBConnection{Engine: "redis", Mode: "invalid"}, ""); err == nil {
		t.Fatal("expected error for unsupported redis mode")
	}
	loopCluster, _, err := buildUniversalOptions(store.DBConnection{
		Engine:       "redis",
		Mode:         "cluster",
		ClusterAddrs: []string{"127.0.0.1:7000", "[::1]:7001", "localhost:7002"},
	}, "", nil)
	if err != nil {
		t.Fatalf("buildUniversalOptions loopback cluster: %v", err)
	}
	if loopCluster.TLSConfig != nil {
		t.Fatalf("expected nil TLSConfig for all-loopback multi-host cluster, got %+v", loopCluster.TLSConfig)
	}
}

func TestRedisPoolReuseEvictAndConfigChange(t *testing.T) {
	c := NewClient(nil)
	defer c.ClosePools()

	conn := store.DBConnection{ID: "redis-p1", Engine: "redis", Host: "127.0.0.1", Port: 6379, DatabaseName: "0"}
	rc1, rel1, err := c.acquire(conn, "pw1")
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	rel1()
	rc2, rel2, err := c.acquire(conn, "pw1")
	if err != nil {
		t.Fatalf("acquire 2: %v", err)
	}
	rel2()
	if rc1 != rc2 {
		t.Fatalf("expected pooled redis.UniversalClient reused for identical (connID, configHash)")
	}
	if rc1.(*redis.Client).Options().ConnMaxIdleTime != redisPoolIdleTTL {
		t.Fatalf("expected ConnMaxIdleTime=%s, got %s", redisPoolIdleTTL, rc1.(*redis.Client).Options().ConnMaxIdleTime)
	}

	rc3, rel3, err := c.acquire(conn, "pw2")
	if err != nil {
		t.Fatalf("acquire changed password: %v", err)
	}
	rel3()
	if rc3 == rc1 {
		t.Fatalf("expected new redis.UniversalClient after password change")
	}

	clusterConn := conn
	clusterConn.Mode = "cluster"
	clusterConn.ClusterAddrs = []string{"127.0.0.1:7000"}
	rcCluster, relCluster, err := c.acquire(clusterConn, "pw2")
	if err != nil {
		t.Fatalf("acquire cluster mode: %v", err)
	}
	relCluster()
	if rcCluster == rc3 {
		t.Fatalf("expected new pooled client when Mode changes")
	}

	EvictPool(conn.ID)
	rc4, rel4, err := c.acquire(conn, "pw2")
	if err != nil {
		t.Fatalf("acquire after EvictPool: %v", err)
	}
	rel4()
	if rc4 == rcCluster {
		t.Fatalf("expected new redis.UniversalClient after EvictPool")
	}
}

func TestTokenizeCommandQuotedAndEscaped(t *testing.T) {
	toks, err := TokenizeCommand(`SET "user:name" "Ada \"Lovelace\"" 'single arg'`)
	if err != nil {
		t.Fatalf("TokenizeCommand: %v", err)
	}
	want := []string{"SET", "user:name", `Ada "Lovelace"`, "single arg"}
	if len(toks) != len(want) {
		t.Fatalf("len=%d want=%d (%v)", len(toks), len(want), toks)
	}
	for i := range want {
		if toks[i] != want[i] {
			t.Fatalf("tok[%d]=%q want %q", i, toks[i], want[i])
		}
	}
	if _, err := TokenizeCommand(`SET foo "unterminated`); err == nil {
		t.Fatal("expected error for unterminated quote")
	}
}

func TestValidateCommandBlocksMutatingSubcommandsReadOnly(t *testing.T) {
	for _, blocked := range []string{"SLOWLOG RESET", "MEMORY PURGE", "LATENCY RESET"} {
		if err := ValidateCommand(blocked, true, true); err == nil {
			t.Fatalf("expected %q blocked in read-only mode", blocked)
		}
	}
	for _, allowed := range []string{"SLOWLOG GET 5", "MEMORY STATS", "LATENCY LATEST"} {
		if err := ValidateCommand(allowed, true, true); err != nil {
			t.Fatalf("expected %q allowed in read-only mode, got %v", allowed, err)
		}
	}
}
