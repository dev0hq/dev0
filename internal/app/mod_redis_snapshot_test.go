package app

import (
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRedisAPIStartShardMonitorGuards(t *testing.T) {
	safeMode := true
	conn := store.DBConnection{
		ID:       "r-prod-eu",
		Label:    "Prod Cluster",
		Engine:   "redis",
		Mode:     "cluster",
		Host:     "127.0.0.1",
		Port:     7000,
		Env:      "prod-eu",
		ReadOnly: false,
	}
	m := NewRedisModule()
	if err := m.Init(Deps{
		Config: func() config.Config { return config.Config{SafeModeDefault: safeMode} },
		ResolveConn: func(string) (store.DBConnection, string, error) {
			return conn, "", nil
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	// Safe mode allows dedicated bounded/redacted MONITOR (aligned with RedisStartMonitor),
	// so with SafeModeDefault=true and confirmProd=true it proceeds past guards to shard discovery.
	if err := m.api.RedisStartShardMonitor(conn.ID, "127.0.0.1:1", true); err == nil || strings.Contains(strings.ToLower(err.Error()), "safe mode") {
		t.Fatalf("expected Safe Mode aligned with RedisStartMonitor (no safe mode block), got %v", err)
	}

	// Read-only connection must strictly block MONITOR even with safeMode=false.
	safeMode = false
	conn.ReadOnly = true
	if err := m.api.RedisStartShardMonitor(conn.ID, "127.0.0.1:7000", true); err == nil || !strings.Contains(strings.ToLower(err.Error()), "read-only") {
		t.Fatalf("expected read-only block for MONITOR, got %v", err)
	}

	// Production env (prod-eu) must require confirmProd=true.
	conn.ReadOnly = false
	if err := m.api.RedisStartShardMonitor(conn.ID, "127.0.0.1:7000", false); err == nil || !strings.Contains(strings.ToLower(err.Error()), "confirmation") {
		t.Fatalf("expected confirmProd block for prod-eu MONITOR, got %v", err)
	}

	// DiffKeyspaceSnapshots works without live server.
	diff, err := m.api.RedisDiffKeyspaceSnapshots(
		`{"key":"a","type":"string","ttlMs":-1,"valueHash":"1"}`,
		`{"key":"b","type":"string","ttlMs":-1,"valueHash":"2"}`,
		true,
	)
	if err != nil || diff.Added != 1 || diff.Removed != 1 {
		t.Fatalf("unexpected snapshot diff: %+v err=%v", diff, err)
	}
}
