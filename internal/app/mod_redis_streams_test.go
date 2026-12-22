package app

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/store"
)

func TestRedisStreamsV2ConfirmProdAndConsoleHistory(t *testing.T) {
	port, stopStub := startStubRedisForAPI(t)
	defer stopStub()

	dbPath := filepath.Join(t.TempDir(), "redis-streams-v2.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	localConn := store.DBConnection{
		ID:     "redis-local",
		Label:  "Local Redis",
		Engine: "redis",
		Host:   "127.0.0.1",
		Port:   port,
		Env:    "local",
	}
	prodConn := store.DBConnection{
		ID:     "redis-prod",
		Label:  "Prod Redis",
		Engine: "redis",
		Host:   "127.0.0.1",
		Port:   port,
		Env:    "production",
	}

	m := NewRedisModule()
	if err := m.Init(Deps{
		DB:     db,
		Config: func() config.Config { return config.Config{SafeModeDefault: true} },
		ResolveConn: func(id string) (store.DBConnection, string, error) {
			if id == prodConn.ID {
				return prodConn, "", nil
			}
			return localConn, "", nil
		},
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	defer func() { _ = m.Close() }()

	// Production confirmProd guards for XTRIM, XACK, PUBLISH
	if _, err := m.api.RedisStreamTrim(prodConn.ID, "events", 50, true, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error on RedisStreamTrim, got %v", err)
	}
	if _, err := m.api.RedisStreamAck(prodConn.ID, "events", "g1", []string{"1-0"}, false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error on RedisStreamAck, got %v", err)
	}
	if _, err := m.api.RedisPublish(prodConn.ID, "ch", "msg", false); err == nil || !strings.Contains(err.Error(), "confirmation") {
		t.Fatalf("expected confirmProd error on RedisPublish, got %v", err)
	}

	// Console history persistence + redaction
	if _, err := m.api.RedisExecConfirmed(localConn.ID, "PING", false); err != nil {
		t.Fatalf("RedisExecConfirmed PING: %v", err)
	}
	_, _ = m.api.RedisExecConfirmed(localConn.ID, "AUTH super-secret-password", false)
	_, _ = m.api.RedisExecConfirmed(localConn.ID, "SET app:api_token topsecret123", false)

	hist, err := m.api.RedisConsoleHistory(localConn.ID, 20)
	if err != nil {
		t.Fatalf("RedisConsoleHistory: %v", err)
	}
	if len(hist) != 3 {
		t.Fatalf("expected 3 history entries, got %d (%+v)", len(hist), hist)
	}
	if strings.Contains(hist[0].Command, "topsecret123") || !strings.Contains(hist[0].Command, "[REDACTED]") {
		t.Fatalf("expected SET api_token redacted, got %q", hist[0].Command)
	}
	if strings.Contains(hist[1].Command, "super-secret-password") || !strings.Contains(hist[1].Command, "[REDACTED]") {
		t.Fatalf("expected AUTH password redacted, got %q", hist[1].Command)
	}
	if hist[2].Command != "PING" || !hist[2].OK {
		t.Fatalf("expected PING ok entry, got %+v", hist[2])
	}

	// 200-entry cap enforcement
	for i := 0; i < 210; i++ {
		m.recordConsoleHistory(m.deps, localConn.ID, fmt.Sprintf("GET k:%d", i), true)
	}
	capped, err := m.api.RedisConsoleHistory(localConn.ID, 250)
	if err != nil {
		t.Fatalf("RedisConsoleHistory capped: %v", err)
	}
	if len(capped) != maxRedisConsoleHistoryEntries {
		t.Fatalf("expected capped at %d entries, got %d", maxRedisConsoleHistoryEntries, len(capped))
	}

	if err := m.api.ClearRedisConsoleHistory(localConn.ID); err != nil {
		t.Fatalf("ClearRedisConsoleHistory: %v", err)
	}
	afterClear, err := m.api.RedisConsoleHistory(localConn.ID, 10)
	if err != nil || len(afterClear) != 0 {
		t.Fatalf("expected empty history after clear, got %d (%v)", len(afterClear), err)
	}
}
