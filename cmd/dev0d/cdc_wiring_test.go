package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	_ "modernc.org/sqlite"
)

func TestRegisterCDCStreamHandlersEndToEndSQLite(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "daemon-cdc.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h.SetMaxOpenConns(1)
	defer func() { _ = h.Close() }()

	if _, err := h.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT, secret TEXT);`); err != nil {
		t.Fatal(err)
	}

	var invalidated atomic.Int64
	srv := daemon.NewServer(daemon.ServerConfig{Version: "11.0.0-test"})
	reg, err := RegisterCDCStreamHandlers(srv, CDCWiringOptions{
		Resolver: func(_ context.Context, _, _ string) (*sql.DB, string, func(), error) {
			return h, "", nil, nil
		},
		OnRedisInvalidate: func(_ context.Context, ev daemon.CDCStreamEvent) error {
			if ev.Table == "items" {
				invalidated.Add(1)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("RegisterCDCStreamHandlers: %v", err)
	}
	defer reg.Close()

	rawStart, _ := json.Marshal(map[string]any{
		"sessionId":      "s-sqlite",
		"engine":         "sqlite",
		"table":          "items",
		"pkColumn":       "id",
		"pollIntervalMs": 100,
	})
	res, err := reg.handleStart(context.Background(), rawStart)
	if err != nil {
		t.Fatalf("handleStart: %v", err)
	}
	st, ok := res.(db.CDCHybridStatus)
	if !ok || st.Mode != db.CDCModeTrigger {
		t.Fatalf("expected trigger mode status, got %#v", res)
	}

	if _, err := h.Exec(`INSERT INTO items (id, name, secret) VALUES (1, 'widget', 'topsecret');`); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	var evs []daemon.CDCStreamEvent
	for time.Now().Before(deadline) {
		evs = reg.Hub().EventsSince("s-sqlite", "items", 0, 10)
		if len(evs) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(evs) == 0 {
		t.Fatal("expected trigger-captured CDC event in daemon hub")
	}
	if evs[0].Op != "insert" || evs[0].Mode != "trigger" || evs[0].Row["secret"] != "[REDACTED]" {
		t.Fatalf("unexpected daemon CDC event: %+v", evs[0])
	}
	if invalidated.Load() == 0 {
		t.Fatal("expected Redis invalidation callback invoked")
	}

	rawStop, _ := json.Marshal(map[string]any{"sessionId": "s-sqlite"})
	if _, err := reg.handleStop(context.Background(), rawStop); err != nil {
		t.Fatalf("handleStop: %v", err)
	}
	listRes, err := reg.handleList(context.Background(), nil)
	if err != nil {
		t.Fatalf("handleList: %v", err)
	}
	if list, ok := listRes.([]db.CDCHybridStatus); !ok || len(list) != 0 {
		t.Fatalf("expected empty session list after stop, got %#v", listRes)
	}
}
