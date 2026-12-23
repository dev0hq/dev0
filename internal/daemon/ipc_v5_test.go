package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"testing"
	"time"
)

func TestIPCv5NegotiationPoolBrokerAndWindowSync(t *testing.T) {
	ep := testEndpoint(t, "v5")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "6.0.0-test", Endpoint: ep})
	broker := NewDBPoolBroker()
	evictedID := ""
	broker.SetOnEvict(func(id string) { evictedID = id })
	_ = broker.Upsert(PoolEntry{ID: "pool-1", ConnID: "c1", Driver: "mysql", Label: "Local MySQL", ActiveConns: 2, IdleConns: 1, TotalQueries: 10})

	hub := NewWindowSyncHub()
	chB, cancelB, err := hub.Subscribe("win-b")
	if err != nil {
		t.Fatalf("Subscribe win-b: %v", err)
	}
	defer cancelB()

	if err := RegisterIPCv5Handlers(srv, broker, hub); err != nil {
		t.Fatalf("RegisterIPCv5Handlers: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := NewClient(ep, DefaultDialTimeout)
	// Negotiate v5
	h5, err := client.Hello(ctx, HelloParams{ClientProtocol: 5, RequestedCapabilities: []string{"db.pool", "window.sync"}})
	if err != nil || h5.ProtocolVersion != 5 || h5.MinProtocolVersion != 4 {
		t.Fatalf("unexpected v5 handshake: res=%+v err=%v", h5, err)
	}
	// Negotiate v4 backward compat
	h4, err := client.Hello(ctx, HelloParams{ClientProtocol: 4})
	if err != nil || h4.ProtocolVersion != 4 || h4.ServerProtocolVersion != 5 {
		t.Fatalf("unexpected v4 handshake: res=%+v err=%v", h4, err)
	}
	// Reject v3
	if _, err := client.Hello(ctx, HelloParams{ClientProtocol: 3}); err == nil {
		t.Fatal("expected v3 handshake rejected")
	}

	// Verify DBPoolBroker RPCs.
	var pools []PoolEntry
	if err := client.Call(ctx, "db.pool.list", nil, &pools); err != nil || len(pools) != 1 || pools[0].ID != "pool-1" {
		t.Fatalf("db.pool.list got=%+v err=%v", pools, err)
	}
	var stats PoolStats
	if err := client.Call(ctx, "db.pool.stats", nil, &stats); err != nil || stats.TotalPools != 1 || stats.TotalActiveConns != 2 {
		t.Fatalf("db.pool.stats got=%+v err=%v", stats, err)
	}
	var evRes map[string]any
	if err := client.Call(ctx, "db.pool.evict", map[string]string{"poolId": "pool-1"}, &evRes); err != nil || evRes["evicted"] != true || evictedID != "pool-1" {
		t.Fatalf("db.pool.evict got=%+v evictedID=%q err=%v", evRes, evictedID, err)
	}

	// Verify WindowSyncHub RPCs.
	if err := client.Call(ctx, "window.register", WindowRecord{WindowID: "win-a", ModuleID: "database", Title: "DB"}, nil); err != nil {
		t.Fatalf("window.register: %v", err)
	}
	var wins []WindowRecord
	if err := client.Call(ctx, "window.list", nil, &wins); err != nil || len(wins) != 1 || wins[0].WindowID != "win-a" {
		t.Fatalf("window.list got=%+v err=%v", wins, err)
	}
	var bcRes map[string]any
	if err := client.Call(ctx, "window.broadcast", WindowSyncMessage{
		Topic:        "workspace.changed",
		SourceWindow: "win-a",
		Payload:      json.RawMessage(`{"path":"C:/app"}`),
	}, &bcRes); err != nil {
		t.Fatalf("window.broadcast: %v", err)
	}
	select {
	case msg := <-chB:
		if msg.Topic != "workspace.changed" || msg.SourceWindow != "win-a" {
			t.Fatalf("unexpected sync msg: %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for window sync broadcast")
	}

	cancel()
	<-done
}

func FuzzDaemonIPCv5(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{"v":5,"type":"request","id":"1","method":"db.pool.list"}`),
		[]byte(`{"v":4,"type":"request","id":"2","method":"window.list"}`),
		[]byte(`{"v":5,"type":"request","id":"3","method":"window.broadcast","params":{"topic":"x","payload":{"ok":true}}}`),
		[]byte(`{"v":3,"type":"request","id":"4","method":"ping"}`),
		[]byte(`{"v":6,"type":"request","id":"5","method":"ping"}`),
	}
	for _, s := range seeds {
		var buf bytes.Buffer
		var hdr [4]byte
		binary.BigEndian.PutUint32(hdr[:], uint32(len(s)))
		buf.Write(hdr[:])
		buf.Write(s)
		f.Add(buf.Bytes())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		fr, err := DecodeFrame(bytes.NewReader(data))
		if err != nil {
			return
		}
		if !ValidateIPCv5Version(fr.Version) {
			t.Fatalf("accepted unsupported version %d", fr.Version)
		}
		if err := fr.Validate(); err != nil {
			t.Fatalf("invalid frame slipped past DecodeFrame: %v", err)
		}
	})
}
