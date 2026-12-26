package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/db"
	"github.com/dev0hq/dev0/internal/store"
)

func TestDBModuleHonorsPoolBrokerV2PinAndDaemonRPCs(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "8.1.0-test", Endpoint: ep})
	daemonBroker := daemon.NewDBPoolBroker()
	if err := daemon.RegisterIPCv5Handlers(srv, daemonBroker, nil); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterPoolBrokerUpsertHandler(srv, daemonBroker); err != nil {
		t.Fatal(err)
	}
	if err := daemon.RegisterIPCv7Handlers(srv, daemon.IPCv7Deps{Broker: daemonBroker}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	tmp := t.TempDir()
	dbFile := filepath.Join(tmp, "broker.sqlite")
	conn := store.DBConnection{
		ID:       "conn-pin-test",
		Label:    "Broker Test",
		Engine:   "sqlite",
		FilePath: dbFile,
	}
	cfg := config.Defaults(p)
	cfg.Daemon.Enabled = true
	deps := Deps{
		Paths:       p,
		Config:      func() config.Config { return cfg },
		ResolveConn: func(id string) (store.DBConnection, string, error) { return conn, "", nil },
		StopCtx:     ctx,
	}
	mod := NewDBModule()
	if err := mod.Init(deps); err != nil {
		t.Fatal(err)
	}
	mod.daemonEndpoint = ep
	defer func() { _ = mod.Close() }()

	if _, err := mod.api.BeginDBTxWithOptions(conn.ID, db.TxOptions{}); err != nil {
		t.Fatalf("BeginDBTxWithOptions: %v", err)
	}
	mod.bgWG.Wait()

	// Daemon broker must have pinned tx.
	if pins := daemonBroker.ListPinnedTx(conn.ID); len(pins) != 1 {
		t.Fatalf("expected 1 pinned tx in daemon broker, got %v", pins)
	}
	// Non-forced evictPool must NOT bypass ErrPoolPinned.
	if err := mod.evictPool(deps, conn.ID); !errors.Is(err, daemon.ErrPoolPinned) {
		t.Fatalf("expected ErrPoolPinned from evictPool, got %v", err)
	}
	// Pool must remain usable and pinned after blocked eviction.
	if st, err := mod.api.GetDBTxStatus(conn.ID); err != nil || !st.Active {
		t.Fatalf("expected active tx after blocked eviction, got %+v err=%v", st, err)
	}

	// Telemetry RPC must reach daemon broker while preserving pin.
	mod.recordPoolUsage(deps, conn)
	mod.bgWG.Wait()
	pools := daemonBroker.List()
	if len(pools) != 1 || pools[0].PinnedTxCount != 1 || pools[0].TotalQueries < 1 {
		t.Fatalf("expected telemetry + pin in daemon broker, got %+v", pools)
	}

	// Commit must unpin locally and on daemon, allowing clean eviction.
	if err := mod.api.CommitDBTx(conn.ID); err != nil {
		t.Fatalf("CommitDBTx: %v", err)
	}
	mod.bgWG.Wait()
	if pins := daemonBroker.ListPinnedTx(conn.ID); len(pins) != 0 {
		t.Fatalf("expected 0 pinned tx after commit, got %v", pins)
	}
	if err := mod.evictPool(deps, conn.ID); err != nil {
		t.Fatalf("evictPool after commit failed: %v", err)
	}
	mod.bgWG.Wait()
	if got := daemonBroker.List(); len(got) != 0 {
		t.Fatalf("expected daemon pool evicted after commit, got %+v", got)
	}
}

func TestDaemonPTYAttachRetainsClientIDOnDetach(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatal(err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "8.1.0-test", Endpoint: ep})
	ptyBackend := newFakeAppPTYBackend()
	mux := daemon.NewPTYMux(ptyBackend, srv)
	if err := daemon.RegisterPTYHandlers(srv, mux); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()
	defer func() { cancel(); <-done }() //nolint:errcheck

	p, err := config.ResolvePaths(filepath.Join(t.TempDir(), "dev0"))
	if err != nil {
		t.Fatal(err)
	}
	_ = p.EnsureDirs()
	tmp := t.TempDir()
	cfg := config.Defaults(p)
	cfg.Daemon.Enabled = true
	cfg.Daemon.OwnPTY = true
	forceOn := true

	makeMod := func() *TerminalModule {
		m := NewTerminalModule()
		if err := m.Init(Deps{
			Paths:  p,
			Config: func() config.Config { return cfg },
		}); err != nil {
			t.Fatal(err)
		}
		m.daemonEndpoint = ep
		m.daemonPTYForce = &forceOn
		return m
	}

	m1 := makeMod()
	m2 := makeMod()
	defer func() { _ = m1.Close() }()
	defer func() { _ = m2.Close() }()

	if err := m1.api.StartLocalPTYWithShell("multi-1", tmp, "bash", 100, 30); err != nil {
		t.Fatalf("m1 start: %v", err)
	}
	if err := m2.api.StartLocalPTYWithShell("multi-1", tmp, "bash", 100, 30); err != nil {
		t.Fatalf("m2 start: %v", err)
	}
	list := mux.List()
	if len(list) != 1 || list[0].AttachedCount != 2 {
		t.Fatalf("expected 2 attached clients, got %+v", list)
	}
	m1.api.CloseLocalPTY("multi-1")
	list = mux.List()
	if len(list) != 1 || list[0].AttachedCount != 1 {
		t.Fatalf("detaching m1 wiped other client! got %+v", list)
	}
	_ = m2.api.KillLocalPTY("multi-1")
	deadline := time.Now().Add(time.Second)
	for len(mux.List()) > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(mux.List()) != 0 {
		t.Fatalf("expected session removed after kill, got %+v", mux.List())
	}
}
