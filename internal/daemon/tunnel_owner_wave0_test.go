package daemon

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type noopTunnelHook struct{}

func (noopTunnelHook) Up(_ context.Context, req TunnelUpRequest) (TunnelRecord, error) {
	return TunnelRecord{ID: req.ID, Kind: req.Kind, LocalAddr: req.LocalAddr, RemoteAddr: req.RemoteAddr}, nil
}

func (noopTunnelHook) Down(_ context.Context, id string) error { return nil }

func TestTunnelOwnerProdGuardAndCapacityBeforeHook(t *testing.T) {
	owner := NewTunnelOwner(true, noopTunnelHook{})
	for _, env := range []string{"prod", "production", "live", "prod-us", "prod_eu", "production-1", "live-east"} {
		if !isProdTunnelEnv(env) {
			t.Fatalf("expected isProdTunnelEnv(%q) = true", env)
		}
		_, err := owner.Up(context.Background(), TunnelUpRequest{
			ID:         "t-prod",
			Kind:       "local",
			LocalAddr:  "127.0.0.1:15432",
			RemoteAddr: "db:5432",
			Env:        env,
		})
		if err == nil || !strings.Contains(err.Error(), "confirmProd") {
			t.Fatalf("expected confirmProd rejection for env=%q, got %v", env, err)
		}
	}

	hookCalls := 0
	counting := &countingTunnelHook{calls: &hookCalls}
	capOwner := NewTunnelOwner(true, counting)
	capOwner.mu.Lock()
	for i := 0; i < maxOwnedTunnels; i++ {
		id := "tun-" + strings.Repeat("x", 1) + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
		capOwner.tunnels[id] = TunnelRecord{ID: id, State: "up"}
	}
	capOwner.mu.Unlock()
	_, err := capOwner.Up(context.Background(), TunnelUpRequest{
		ID:         "overflow-tun",
		Kind:       "local",
		LocalAddr:  "127.0.0.1:15433",
		RemoteAddr: "db:5432",
	})
	if err == nil || !strings.Contains(err.Error(), "full") {
		t.Fatalf("expected registry full error, got %v", err)
	}
	if hookCalls != 0 {
		t.Fatalf("expected hook.Up not called when registry full, got %d calls", hookCalls)
	}
}

type countingTunnelHook struct {
	calls *int
}

func (c *countingTunnelHook) Up(_ context.Context, req TunnelUpRequest) (TunnelRecord, error) {
	*c.calls++
	return TunnelRecord{ID: req.ID, Kind: req.Kind, LocalAddr: req.LocalAddr, RemoteAddr: req.RemoteAddr}, nil
}

func (c *countingTunnelHook) Down(_ context.Context, _ string) error { return nil }

type barrierTunnelHook struct {
	mu       sync.Mutex
	entered  atomic.Int32
	release  chan struct{}
	downIDs  []string
	onceOpen sync.Once
}

func (b *barrierTunnelHook) Up(_ context.Context, req TunnelUpRequest) (TunnelRecord, error) {
	if b.entered.Add(1) == 2 {
		b.onceOpen.Do(func() { close(b.release) })
	}
	<-b.release
	return TunnelRecord{ID: req.ID, Kind: req.Kind, LocalAddr: req.LocalAddr, RemoteAddr: req.RemoteAddr}, nil
}

func (b *barrierTunnelHook) Down(_ context.Context, id string) error {
	b.mu.Lock()
	b.downIDs = append(b.downIDs, id)
	b.mu.Unlock()
	return nil
}

func TestTunnelOwnerPostDialCapRollback(t *testing.T) {
	hook := &barrierTunnelHook{release: make(chan struct{})}
	owner := NewTunnelOwner(true, hook)
	owner.mu.Lock()
	for i := 0; i < maxOwnedTunnels-1; i++ {
		id := "pre-" + string(rune('a'+(i%26))) + string(rune('0'+(i/26)))
		owner.tunnels[id] = TunnelRecord{ID: id, State: "up"}
	}
	owner.mu.Unlock()

	errs := make([]error, 2)
	ids := []string{"race-1", "race-2"}
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = owner.Up(context.Background(), TunnelUpRequest{
				ID:         ids[idx],
				Kind:       "local",
				LocalAddr:  "127.0.0.1:15440",
				RemoteAddr: "db:5432",
			})
		}(i)
	}
	wg.Wait()

	var okCount, fullCount int
	var loserID string
	for i, err := range errs {
		if err == nil {
			okCount++
		} else if strings.Contains(err.Error(), "full") {
			fullCount++
			loserID = ids[i]
		} else {
			t.Fatalf("unexpected error for %s: %v", ids[i], err)
		}
	}
	if okCount != 1 || fullCount != 1 {
		t.Fatalf("expected 1 success and 1 full error, got ok=%d full=%d errs=%v", okCount, fullCount, errs)
	}
	hook.mu.Lock()
	downs := append([]string(nil), hook.downIDs...)
	hook.mu.Unlock()
	if len(downs) != 1 || downs[0] != loserID {
		t.Fatalf("expected hook.Down rollback for loser %q, got %v", loserID, downs)
	}
}
