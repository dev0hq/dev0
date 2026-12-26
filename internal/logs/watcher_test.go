package logs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNextWatchIntervalAdaptiveBackoff(t *testing.T) {
	if got := nextWatchInterval(WatchBackoffMin, false, WatchBackoffMin, WatchBackoffMax); got != 200*time.Millisecond {
		t.Fatalf("expected 200ms, got %v", got)
	}
	d := WatchBackoffMin
	for i := 0; i < 10; i++ {
		d = nextWatchInterval(d, false, WatchBackoffMin, WatchBackoffMax)
	}
	if d != WatchBackoffMax {
		t.Fatalf("expected capped at %v, got %v", WatchBackoffMax, d)
	}
	if got := nextWatchInterval(WatchBackoffMax, true, WatchBackoffMin, WatchBackoffMax); got != WatchBackoffMin {
		t.Fatalf("expected reset to %v on active, got %v", WatchBackoffMin, got)
	}
}

func TestWatchFileWithConfigStreamsAndResets(t *testing.T) {
	p := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(p, []byte("initial\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	got := make(chan Entry, 4)
	go func() {
		_ = WatchFileWithConfig(ctx, p, "plain", nil, WatchBackoffConfig{
			MinInterval: 5 * time.Millisecond,
			MaxInterval: 40 * time.Millisecond,
		}, func(e Entry) {
			got <- e
		})
	}()

	time.Sleep(25 * time.Millisecond)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("live-line-1\n")
	_ = f.Close()

	select {
	case e := <-got:
		if e.Message != "live-line-1" {
			t.Fatalf("unexpected entry: %+v", e)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for adaptive watcher entry")
	}
}
