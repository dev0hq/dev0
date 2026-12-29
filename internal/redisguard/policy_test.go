package redisguard

import "testing"

func TestTokenizeCommandQuotedAndEscaped(t *testing.T) {
	toks, err := TokenizeCommand(`SET "user:name" "Ada \"Lovelace\"\n" 'single arg' foo\ bar`)
	if err != nil {
		t.Fatalf("TokenizeCommand: %v", err)
	}
	want := []string{"SET", "user:name", "Ada \"Lovelace\"\n", "single arg", "foo bar"}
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

func TestValidateCommandAndArgs(t *testing.T) {
	if err := ValidateCommand("   ", true, true); err == nil {
		t.Fatal("expected empty command error")
	}
	for _, cmd := range []string{
		"FLUSHDB", "FLUSHALL", "KEYS *", "SHUTDOWN", "DEBUG SLEEP 1",
		"EVAL 'return 1' 0", "EVALSHA abc 0", "FUNCTION LIST", "FCALL fn 0",
		"SCRIPT FLUSH", "MODULE LOAD x.so", "CONFIG SET dir /tmp",
		"SLAVEOF 1.2.3.4 6379", "REPLICAOF NO ONE", "ACL SETUSER x on",
		"SWAPDB 0 1", "RESTORE k 0 v", "MIGRATE 1.2.3.4 6379 k 0 100",
		"SAVE", "BGSAVE", "BGREWRITEAOF", "CLIENT KILL", "CLUSTER RESET",
		"FAILOVER", "MONITOR", "MULTI", "SELECT 1", "SUBSCRIBE a",
	} {
		if err := ValidateCommand(cmd, false, true); err == nil {
			t.Fatalf("expected %q blocked by Safe Mode", cmd)
		}
	}
	for _, cmd := range []string{
		"SET foo bar", "RENAME a b", "APPEND a x", "GETSET a b",
		"EVAL 'return 1' 0", "UNKNOWNCMD",
		"SLOWLOG RESET", "MEMORY PURGE", "LATENCY RESET",
	} {
		if err := ValidateCommand(cmd, true, false); err == nil {
			t.Fatalf("expected %q blocked by read-only allowlist", cmd)
		}
	}
	for _, cmd := range []string{
		"GET session:1", "HGETALL user:1", "SMEMBERS tags", "SCAN 0",
		"ZRANGE leaderboard 0 10", "INFO", "PING",
		"SLOWLOG GET 5", "MEMORY STATS", "LATENCY LATEST",
		"GEOSEARCH places FROMLONLAT 0 0 BYRADIUS 1 km",
	} {
		if err := ValidateCommand(cmd, true, true); err != nil {
			t.Fatalf("expected %q allowed: %v", cmd, err)
		}
	}
	if err := ValidateArgs(nil, false, false); err == nil {
		t.Fatal("expected nil args rejected")
	}
}
