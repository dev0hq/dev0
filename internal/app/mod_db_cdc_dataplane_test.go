package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
	_ "modernc.org/sqlite"
)

func TestDBCDCDaemonStreamingCreditRefillAndFallback(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "11.0.0-test", Endpoint: ep})
	hub := daemon.NewCDCEventHub(500, nil)
	if err := daemon.RegisterCDCStreamHandler(srv, hub); err != nil {
		t.Fatal(err)
	}
	var ownedMu sync.Mutex
	owned := true
	sessions := make(map[string]db.CDCHybridStatus)

	requireOwned := func() error {
		ownedMu.Lock()
		defer ownedMu.Unlock()
		if !owned {
			return daemon.ErrDataPlaneNotOwned
		}
		return nil
	}
	if err := srv.Register("db.cdc.start", func(_ context.Context, raw json.RawMessage) (any, error) {
		if err := requireOwned(); err != nil {
			return nil, err
		}
		var req DaemonCDCStartRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		st := db.CDCHybridStatus{
			CDCStatus: db.CDCStatus{
				SessionID: req.SessionID,
				Running:   true,
				Engine:    req.Engine,
				Table:     req.Table,
				Source:    "sqlite_trigger",
				Mode:      string(db.CDCModeTrigger),
				ViaDaemon: true,
			},
			Mode: db.CDCModeTrigger,
		}
		ownedMu.Lock()
		sessions[req.SessionID] = st
		ownedMu.Unlock()
		return st, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Register("db.cdc.stop", func(_ context.Context, raw json.RawMessage) (any, error) {
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(raw, &p)
		ownedMu.Lock()
		delete(sessions, p.SessionID)
		ownedMu.Unlock()
		return map[string]any{"stopped": true, "sessionId": p.SessionID}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Register("db.cdc.poll", func(_ context.Context, raw json.RawMessage) (any, error) {
		if err := requireOwned(); err != nil {
			return nil, err
		}
		var p struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(raw, &p)
		ev := hub.Publish(context.Background(), daemon.CDCStreamEvent{
			SessionID: p.SessionID,
			Engine:    "sqlite",
			Table:     "items",
			Op:        "insert",
			PK:        "999",
			Mode:      "trigger",
			Source:    "sqlite_trigger",
		})
		ownedMu.Lock()
		st := sessions[p.SessionID]
		st.EventCount++
		sessions[p.SessionID] = st
		ownedMu.Unlock()
		return DaemonCDCPollResponse{Events: []daemon.CDCStreamEvent{ev}, Status: st}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Register("db.cdc.list", func(_ context.Context, _ json.RawMessage) (any, error) {
		if err := requireOwned(); err != nil {
			return nil, err
		}
		ownedMu.Lock()
		out := make([]db.CDCHybridStatus, 0, len(sessions))
		for _, st := range sessions {
			out = append(out, st)
		}
		ownedMu.Unlock()
		return out, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.Register("db.cdc.events", func(_ context.Context, raw json.RawMessage) (any, error) {
		if err := requireOwned(); err != nil {
			return nil, err
		}
		var p struct {
			SessionID string `json:"sessionId"`
			Table     string `json:"table"`
			SinceSeq  uint64 `json:"sinceSeq"`
			Limit     int    `json:"limit"`
		}
		_ = json.Unmarshal(raw, &p)
		return hub.EventsSince(p.SessionID, p.Table, p.SinceSeq, p.Limit), nil
	}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	dbPath := filepath.Join(t.TempDir(), "fallback.sqlite")
	h, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT);`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	conn := store.DBConnection{ID: "sqlite-dp", Label: "DP", Engine: "sqlite", FilePath: dbPath, Env: "local"}
	bus := NewEventBus()
	emitted := make(chan DBCDCLiveEvent, 200)
	busEvs := make(chan DBCDCLiveEvent, 200)
	unsub := Subscribe[DBCDCLiveEvent](bus, daemon.CDCEventTopic, func(le DBCDCLiveEvent) {
		select {
		case busEvs <- le:
		default:
		}
	})
	defer unsub()

	m := NewDBModule()
	if err := m.Init(Deps{
		Config: func() config.Config {
			return config.Config{Daemon: config.DaemonConfig{Enabled: true, OwnDataPlane: true}}
		},
		ResolveConn: func(string) (store.DBConnection, string, error) { return conn, "", nil },
		Bus:         bus,
		EventsEmit: func(name string, data ...any) {
			if name == daemon.CDCEventTopic && len(data) == 1 {
				if le, ok := data[0].(DBCDCLiveEvent); ok {
					select {
					case emitted <- le:
					default:
					}
				}
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.daemonEndpoint = ep
	m.mu.Unlock()
	defer func() { _ = m.Close() }()

	st, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID: "dp-sess",
		ConnID:    conn.ID,
		Table:     "items",
	})
	if err != nil {
		t.Fatalf("StartDBCDCSession via daemon: %v", err)
	}
	if !st.ViaDaemon || st.Mode != "trigger" || !st.Running {
		t.Fatalf("expected daemon trigger status, got %+v", st)
	}

	// Publish more than DefaultStreamInitialCredits to verify automatic credit refill.
	totalToSend := daemon.DefaultStreamInitialCredits + 20
	for i := range totalToSend {
		hub.Publish(ctx, daemon.CDCStreamEvent{
			SessionID: "dp-sess",
			Engine:    "sqlite",
			Table:     "items",
			Op:        "insert",
			PK:        fmt.Sprintf("%d", i+1),
			Mode:      "trigger",
			Source:    "sqlite_trigger",
		})
	}
	deadline := time.After(5 * time.Second)
	gotEmit, gotBus := 0, 0
	for gotEmit < totalToSend || gotBus < totalToSend {
		select {
		case <-emitted:
			gotEmit++
		case <-busEvs:
			gotBus++
		case <-deadline:
			t.Fatalf("timed out waiting for credit-refilled CDC stream: emitted=%d bus=%d want=%d", gotEmit, gotBus, totalToSend)
		}
	}

	pollRes, err := m.api.PollDBCDCSession("dp-sess")
	if err != nil || len(pollRes.Events) == 0 || !pollRes.Status.ViaDaemon {
		t.Fatalf("PollDBCDCSession via daemon failed: res=%+v err=%v", pollRes, err)
	}
	evs, err := m.api.ListDBCDCEvents("dp-sess", 0, 5)
	if err != nil || len(evs) != 5 {
		t.Fatalf("ListDBCDCEvents via daemon failed: len=%d err=%v", len(evs), err)
	}
	if list := m.api.ListDBCDCSessions(); len(list) != 1 || !list[0].ViaDaemon {
		t.Fatalf("ListDBCDCSessions unexpected: %+v", list)
	}
	if err := m.api.StopDBCDCSession("dp-sess"); err != nil {
		t.Fatalf("StopDBCDCSession via daemon failed: %v", err)
	}

	// Ownership revoked -> transparent fallback to in-process.
	ownedMu.Lock()
	owned = false
	ownedMu.Unlock()
	fbSt, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "fb-sess",
		ConnID:         conn.ID,
		Table:          "items",
		PollIntervalMs: 5000,
	})
	if err != nil {
		t.Fatalf("expected fallback to in-process, got error: %v", err)
	}
	if fbSt.ViaDaemon {
		t.Fatalf("expected fallback status ViaDaemon=false, got %+v", fbSt)
	}
	_ = m.api.StopDBCDCSession("fb-sess")

	// InProcess=true -> always bypasses daemon even when owned=true.
	ownedMu.Lock()
	owned = true
	ownedMu.Unlock()
	m.mu.Lock()
	m.deps.InProcess = true
	m.mu.Unlock()
	ipSt, err := m.api.StartDBCDCSession(DBCDCStartRequest{
		SessionID:      "ip-sess",
		ConnID:         conn.ID,
		Table:          "items",
		PollIntervalMs: 5000,
	})
	if err != nil || ipSt.ViaDaemon {
		t.Fatalf("expected InProcess bypass ViaDaemon=false, got st=%+v err=%v", ipSt, err)
	}
	_ = m.api.StopDBCDCSession("ip-sess")
}
