package daemon

import (
	"context"
	"strings"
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
