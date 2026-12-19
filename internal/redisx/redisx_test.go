package redisx

import (
	"crypto/tls"
	"testing"

	"github.com/dev0hq/dev0/internal/store"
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
	if rc.Options().TLSConfig == nil || rc.Options().TLSConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("expected TLS 1.2+ for non-loopback redis host, got %+v", rc.Options().TLSConfig)
	}
	rcDisabled, err := c.open(store.DBConnection{Engine: "redis", Host: "redis.example.com", TLSMode: "disable"}, "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	defer rcDisabled.Close()
	if rcDisabled.Options().TLSConfig != nil {
		t.Fatalf("expected nil TLSConfig when TLSMode=disable")
	}
}
