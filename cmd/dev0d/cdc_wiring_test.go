package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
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

func TestCDCStreamHandlersOwnershipAndPoll(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "poll-cdc.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	h.SetMaxOpenConns(1)
	defer func() { _ = h.Close() }()
	if _, err := h.Exec(`CREATE TABLE orders (id INTEGER PRIMARY KEY, item TEXT);`); err != nil {
		t.Fatal(err)
	}

	var owned atomic.Bool
	owned.Store(false)
	srv := daemon.NewServer(daemon.ServerConfig{Version: "11.0.0-test"})
	reg, err := RegisterCDCStreamHandlers(srv, CDCWiringOptions{
		Resolver: func(_ context.Context, _, _ string) (*sql.DB, string, func(), error) {
			return h, "", nil, nil
		},
		CheckOwned: owned.Load,
	})
	if err != nil {
		t.Fatalf("RegisterCDCStreamHandlers: %v", err)
	}
	defer reg.Close()

	rawStart, _ := json.Marshal(map[string]any{
		"sessionId":      "s-poll",
		"engine":         "sqlite",
		"table":          "orders",
		"pkColumn":       "id",
		"pollIntervalMs": 60000,
	})
	if _, err := reg.handleStart(context.Background(), rawStart); !errors.Is(err, daemon.ErrDataPlaneNotOwned) {
		t.Fatalf("expected ErrDataPlaneNotOwned when not owned, got %v", err)
	}
	rawPoll, _ := json.Marshal(map[string]any{"sessionId": "s-poll"})
	if _, err := reg.handlePoll(context.Background(), rawPoll); !errors.Is(err, daemon.ErrDataPlaneNotOwned) {
		t.Fatalf("expected ErrDataPlaneNotOwned on poll when not owned, got %v", err)
	}

	owned.Store(true)
	res, err := reg.handleStart(context.Background(), rawStart)
	if err != nil {
		t.Fatalf("handleStart: %v", err)
	}
	st, ok := res.(db.CDCHybridStatus)
	if !ok || !st.Running || !st.ViaDaemon || st.Mode != db.CDCModeTrigger || st.Source != "sqlite_trigger" {
		t.Fatalf("unexpected start status: %#v", res)
	}

	// Wait for the initial background poll cycle to complete before inserting so handlePoll deterministically captures the event.
	waitDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDeadline) {
		rawStatus, _ := json.Marshal(map[string]any{"sessionId": "s-poll"})
		if cur, sErr := reg.handleStatus(context.Background(), rawStatus); sErr == nil {
			if cst, ok := cur.(db.CDCHybridStatus); ok && cst.LastPollAtMs > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := h.Exec(`INSERT INTO orders (id, item) VALUES (10, 'book');`); err != nil {
		t.Fatal(err)
	}
	pollRes, err := reg.handlePoll(context.Background(), rawPoll)
	if err != nil {
		t.Fatalf("handlePoll: %v", err)
	}
	pm, ok := pollRes.(map[string]any)
	if !ok {
		t.Fatalf("unexpected poll result type: %T", pollRes)
	}
	evs, _ := pm["events"].([]daemon.CDCStreamEvent)
	pst, _ := pm["status"].(db.CDCHybridStatus)
	if len(evs) == 0 || !pst.Running || !pst.ViaDaemon || pst.Mode != db.CDCModeTrigger || pst.EventCount == 0 {
		t.Fatalf("unexpected poll result: evs=%+v status=%+v", evs, pst)
	}

	// Stopping must still succeed after ownership is revoked.
	owned.Store(false)
	if _, err := reg.handleStop(context.Background(), rawPoll); err != nil {
		t.Fatalf("expected handleStop to succeed when ownership disabled, got %v", err)
	}
}

func TestBuildDaemonPostgresConnString(t *testing.T) {
	dsn := buildDaemonPostgresConnString(store.DBConnection{
		Engine:       "postgres",
		Host:         "db.internal",
		Port:         5433,
		Username:     "repl",
		DatabaseName: "appdb",
		ReadOnly:     true,
		TLSMode:      "verify-ca",
	}, "p@ss:w/ord")
	for _, want := range []string{"postgres://repl:p%40ss%3Aw%2Ford@db.internal:5433/appdb", "sslmode=verify-ca", "default_transaction_read_only=on"} {
		if !strings.Contains(dsn, want) {
			t.Fatalf("expected %q in %q", want, dsn)
		}
	}
	localDSN := buildDaemonPostgresConnString(store.DBConnection{Engine: "postgres", Host: "127.0.0.1"}, "")
	if !strings.Contains(localDSN, "sslmode=disable") {
		t.Fatalf("expected loopback default sslmode=disable, got %q", localDSN)
	}
}
