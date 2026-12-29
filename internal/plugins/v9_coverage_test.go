package plugins

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
)

func TestV9ProtocolV7StreamCancelAndDrop(t *testing.T) {
	var logs []string
	client := NewRPCClient(nopWriteCloser{io.Discard}, bytes.NewReader(nil), 0, nil)
	defer func() { _ = client.Close() }()
	sup := NewSupervisor(SupervisorConfig{
		OnLog: func(id, level, msg string) {
			logs = append(logs, id+":"+level+":"+msg)
		},
	})
	mp := &managedPlugin{
		client: client,
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:           "pg-stream",
				Capabilities: []string{CapDBDriverStream},
			},
		},
	}

	st := mp.registerStream("st-1")
	if got, ok := mp.lookupStream("st-1"); !ok || got != st {
		t.Fatal("expected registered stream lookup hit")
	}

	// Fill buffer completely, then verify non-blocking delivery drops/cancels instead of deadlocking.
	for i := 0; i < dbStreamEventBufCap+8; i++ {
		sup.deliverStreamEventNonBlocking(mp, st, dbStreamEvent{
			chunk: DBQueryStreamChunk{StreamID: "st-1", Rows: [][]any{{i}}},
		})
	}
	// Stream cancellation must close cancelCh exactly once and remain safe on repeat calls.
	st.cancel()
	select {
	case <-st.cancelCh:
	default:
		t.Fatal("expected stream cancelCh closed after overflow/cancel")
	}
	mp.unregisterStream("st-1", st)
	if _, ok := mp.lookupStream("st-1"); ok {
		t.Fatal("expected stream removed after unregister")
	}

	// Unauthorized plugin without db:driver:stream capability must ignore notifications.
	mpNoCap := &managedPlugin{
		plugin: DiscoveredPlugin{
			Manifest: PluginManifest{
				ID:           "no-stream",
				Capabilities: []string{CapDBDriver},
			},
		},
	}
	st2 := mpNoCap.registerStream("st-2")
	sup.handleDBStreamNotification(mpNoCap, "db.query.stream.chunk", json.RawMessage(`{"streamId":"st-2","rows":[[1]]}`))
	if len(st2.events) != 0 {
		t.Fatalf("expected 0 events delivered without %s capability, got %d", CapDBDriverStream, len(st2.events))
	}
	mpNoCap.unregisterStream("st-2", st2)
	if len(logs) == 0 {
		t.Fatal("expected warning log when plugin sends stream notification without capability")
	}
}
