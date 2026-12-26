package app

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/redisx"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRedisConnectionsLosslessMigrationAndCRUD(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dev0.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Seed a SQL connection and a legacy Redis connection inside db_connections.
	if err := st.SaveDBConnection(store.DBConnection{
		ID: "sql-1", Label: "App MySQL", Engine: "mysql", Host: "127.0.0.1", Port: 3306, Username: "root", DatabaseName: "app", Env: "local",
	}); err != nil {
		t.Fatalf("seed sql: %v", err)
	}
	if err := st.SaveDBConnection(store.DBConnection{
		ID: "rds-legacy", Label: "Legacy Cache", Engine: "redis", Host: "127.0.0.1", Port: 6380, DatabaseName: "2", SecretRef: "sec_legacy", Env: "staging", ReadOnly: true, TLSMode: "disable", Mode: "standalone",
	}); err != nil {
		t.Fatalf("seed legacy redis: %v", err)
	}

	secrets := newMemSecretStore()
	_ = secrets.Set("sec_legacy", "old-pass")

	rm := NewRedisModule()
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		DB:      st,
		Secrets: secrets,
	}); err != nil {
		t.Fatalf("RedisModule.Init: %v", err)
	}
	defer func() { _ = rm.Close() }()

	// Verify dev0.bak.*.bak.db snapshot exists.
	entries, _ := os.ReadDir(dir)
	foundBak := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dev0.bak.") && strings.HasSuffix(e.Name(), ".bak.db") {
			foundBak = true
			break
		}
	}
	if !foundBak {
		t.Fatalf("expected dev0.bak.*.bak.db backup before redis_connections migration")
	}

	// Verify legacy Redis row moved out of db_connections into redis_connections.
	sqlConns, err := st.ListDBConnections()
	if err != nil {
		t.Fatalf("ListDBConnections: %v", err)
	}
	if len(sqlConns) != 1 || sqlConns[0].ID != "sql-1" {
		t.Fatalf("expected only sql-1 remaining in db_connections, got %+v", sqlConns)
	}

	rdsConns, err := rm.api.ListRedisConnections()
	if err != nil {
		t.Fatalf("ListRedisConnections: %v", err)
	}
	if len(rdsConns) != 1 || rdsConns[0].ID != "rds-legacy" || rdsConns[0].Port != 6380 || rdsConns[0].DatabaseIndex != 2 || rdsConns[0].SecretRef != "sec_legacy" {
		t.Fatalf("unexpected migrated redis connection: %+v", rdsConns)
	}

	// Create a new RESP3 Redis connection with OS keyring secret.
	saved, err := rm.api.SaveRedisConnection(store.RedisConnection{
		Label:    "Local RESP3",
		Host:     "127.0.0.1",
		Port:     6379,
		Protocol: 3,
		Env:      "local",
	}, "s3cr3t-redis-pw")
	if err != nil || saved.ID == "" || saved.SecretRef == "" || saved.Protocol != 3 {
		t.Fatalf("SaveRedisConnection: %+v err=%v", saved, err)
	}
	gotPw, err := secrets.Get(saved.SecretRef)
	if err != nil || gotPw != "s3cr3t-redis-pw" {
		t.Fatalf("expected secret in keyring, got %q err=%v", gotPw, err)
	}

	if err := rm.api.DeleteRedisConnection(saved.ID); err != nil {
		t.Fatalf("DeleteRedisConnection: %v", err)
	}
	if _, err := secrets.Get(saved.SecretRef); err == nil {
		t.Fatal("expected deleted redis connection secret removed from keyring")
	}
}

func TestRedisLiveTelemetryEventBusAndModules(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				w := bufio.NewWriter(c)
				for {
					args, err := readMiniRESP(r)
					if err != nil || len(args) == 0 {
						return
					}
					switch strings.ToUpper(args[0]) {
					case "HELLO":
						fmt.Fprint(w, "-ERR unknown command 'HELLO'\r\n")
					case "CLIENT":
						fmt.Fprint(w, "+OK\r\n")
					case "INFO":
						payload := "# Memory\r\nused_memory:524288\r\nused_memory_peak:1048576\r\n# Stats\r\ninstantaneous_ops_per_sec:88\r\nkeyspace_hits:90\r\nkeyspace_misses:10\r\n# Clients\r\nconnected_clients:4\r\n# Keyspace\r\ndb0:keys=25,expires=2,avg_ttl=1000\r\n"
						fmt.Fprintf(w, "$%d\r\n%s\r\n", len(payload), payload)
					case "MODULE":
						fmt.Fprint(w, "*1\r\n*4\r\n$4\r\nname\r\n$6\r\nReJSON\r\n$3\r\nver\r\n:20609\r\n")
					default:
						fmt.Fprint(w, "+OK\r\n")
					}
					if w.Flush() != nil {
						return
					}
				}
			}(nc)
		}
	}()
	defer func() {
		_ = ln.Close()
		<-done
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	st, err := store.Open(filepath.Join(t.TempDir(), "tel.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	bus := NewEventBus()
	ch := make(chan redisx.TelemetrySample, 4)
	unsub := Subscribe(bus, "redis:telemetry", func(s redisx.TelemetrySample) {
		select {
		case ch <- s:
		default:
		}
	})
	defer unsub()

	rm := NewRedisModule()
	rm.telemetryInterval = 50 * time.Millisecond
	if err := rm.Init(Deps{
		StopCtx: context.Background(),
		DB:      st,
		Secrets: newMemSecretStore(),
		Bus:     bus,
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = rm.Close() }()

	saved, err := rm.api.SaveRedisConnection(store.RedisConnection{
		Label:   "Live Tel",
		Host:    "127.0.0.1",
		Port:    port,
		TLSMode: "disable",
	}, "")
	if err != nil {
		t.Fatalf("SaveRedisConnection: %v", err)
	}

	mods, err := rm.api.RedisDetectModules(saved.ID)
	if err != nil || !redisx.HasRedisJSON(mods) {
		t.Fatalf("expected ReJSON module detected, got %+v err=%v", mods, err)
	}

	if err := rm.api.StartRedisTelemetry(saved.ID); err != nil {
		t.Fatalf("StartRedisTelemetry: %v", err)
	}
	select {
	case sample := <-ch:
		if sample.ConnID != saved.ID || sample.UsedMemoryBytes != 524288 || sample.OpsPerSec != 88 || sample.TotalKeys != 25 {
			t.Fatalf("unexpected telemetry sample: %+v", sample)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for redis:telemetry event")
	}
	rm.api.StopRedisTelemetry()
}
