package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestV9DataPlaneBrokerOwnershipAndStreams(t *testing.T) {
	dp := NewDataPlaneBroker(NewDBPoolBroker(), false)
	if dp.IsOwned() {
		t.Fatal("expected unowned broker initially")
	}
	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "s1", PoolID: "p1", ConnID: "c1", Kind: DataPlaneStreamSQL}); !errors.Is(err, ErrDataPlaneNotOwned) {
		t.Fatalf("expected ErrDataPlaneNotOwned, got %v", err)
	}

	dp.SetOwned(true)
	dp.recordPoolActivity(DataPlanePoolMeta{ID: "pool-1", ConnID: "conn-1", Driver: "postgres", Label: "Local PG", ActiveConns: 1}, 2)
	view, err := dp.AttachConsumer("pool-1", "win-1")
	if err != nil {
		t.Fatalf("AttachConsumer: %v", err)
	}
	if view.EngineKind != "sql" || len(view.Consumers) != 1 || view.Consumers[0] != "win-1" {
		t.Fatalf("unexpected pool view: %+v", view)
	}

	entry, err := dp.RegisterStream(DataPlaneStreamEntry{
		ID:         "stream-1",
		PoolID:     "pool-1",
		ConnID:     "conn-1",
		Kind:       DataPlaneStreamSQL,
		ConsumerID: "win-1",
	})
	if err != nil {
		t.Fatalf("RegisterStream: %v", err)
	}
	if !entry.Active {
		t.Fatal("expected registered stream active")
	}
	cancelled := make(chan string, 1)
	dp.SetOnCancelStream(func(streamID string) { cancelled <- streamID })

	hb, err := dp.HeartbeatStream("stream-1", 5, 128)
	if err != nil {
		t.Fatalf("HeartbeatStream: %v", err)
	}
	if hb.EventsSent != 5 || hb.BytesSent != 128 {
		t.Fatalf("unexpected heartbeat counters: %+v", hb)
	}

	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "bad", PoolID: "pool-1", ConnID: "conn-1", Kind: "invalid"}); err == nil {
		t.Fatal("expected invalid stream kind rejected")
	}

	if n := dp.CancelPoolStreams("pool-1"); n != 1 {
		t.Fatalf("expected 1 cancelled stream, got %d", n)
	}
	select {
	case got := <-cancelled:
		if got != "stream-1" {
			t.Fatalf("onCancel got %q, want stream-1", got)
		}
	default:
		t.Fatal("expected onCancelStream callback invoked")
	}

	if _, err := dp.RegisterStream(DataPlaneStreamEntry{ID: "stream-2", PoolID: "pool-1", ConnID: "conn-1", Kind: DataPlaneStreamPubSub, ConsumerID: "win-1"}); err != nil {
		t.Fatalf("RegisterStream stream-2: %v", err)
	}
	if n := dp.DetachConsumerEverywhere("win-1"); n != 1 {
		t.Fatalf("expected 1 cancelled stream on DetachConsumerEverywhere, got %d", n)
	}
	if pools := dp.ListPools(); len(pools) != 1 || len(pools[0].Consumers) != 0 {
		t.Fatalf("expected win-1 detached from pool-1, got %+v", pools)
	}
	evicted, err := dp.EvictPool("pool-1", false)
	if err != nil || !evicted {
		t.Fatalf("expected detached pool evicted, got evicted=%v err=%v", evicted, err)
	}
	st := dp.Status()
	if !st.Owned || st.EvictedCount != 1 || st.ActivePools != 0 || st.ActiveStreams != 0 {
		t.Fatalf("unexpected DataPlaneStatus: %+v", st)
	}
}

func TestV9DataPlaneIPCHandlerRegistrationAndDecode(t *testing.T) {
	srv := NewServer(ServerConfig{Version: "9.0.0"})
	dp := NewDataPlaneBroker(NewDBPoolBroker(), true)
	if err := RegisterDBPoolBrokerV3Handlers(srv, dp); err != nil {
		t.Fatalf("RegisterDBPoolBrokerV3Handlers: %v", err)
	}

	// Verify decodeDP rejects empty or malformed JSON params.
	if _, err := decodeDP[DataPlaneSQLQueryRequest](nil, "dataplane.sql.query"); err == nil {
		t.Fatal("expected nil params rejected by decodeDP")
	}
	if _, err := decodeDP[DataPlaneSQLQueryRequest](json.RawMessage(`{bad`), "dataplane.sql.query"); err == nil {
		t.Fatal("expected malformed JSON rejected by decodeDP")
	}
	if _, err := unregisterStreamRPC(srv, dp, json.RawMessage(`{"streamId":"missing"}`)); err != nil {
		t.Fatalf("unregisterStreamRPC missing should not error: %v", err)
	}
	if _, err := dp.requireExecutor(); err == nil {
		t.Fatal("expected missing executor error")
	}
	_ = context.Background()
}
