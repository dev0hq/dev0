package daemon

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
)

type fakeRuntimeHost struct {
	mu       sync.Mutex
	statuses map[string]services.ServiceStatus
	entries  []logs.Entry
}

func newFakeRuntimeHost() *fakeRuntimeHost {
	return &fakeRuntimeHost{
		statuses: map[string]services.ServiceStatus{
			"nginx": {ID: "nginx", Name: "Nginx", Status: "stopped", ActivePort: 80},
			"redis": {ID: "redis", Name: "Redis", Status: "running", PID: 4242, ActivePort: 6379},
		},
		entries: []logs.Entry{
			{TS: "12:00:00", Source: "nginx", Level: "info", Message: "ready"},
		},
	}
}

func (f *fakeRuntimeHost) ListStatuses() []services.ServiceStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]services.ServiceStatus, 0, len(f.statuses))
	for _, st := range f.statuses {
		out = append(out, st)
	}
	return out
}

func (f *fakeRuntimeHost) Start(id string) (services.ServiceStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.statuses[id]
	st.ID = id
	st.Status = "running"
	st.PID = 9001
	f.statuses[id] = st
	return st, nil
}

func (f *fakeRuntimeHost) Stop(id string) (services.ServiceStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.statuses[id]
	st.ID = id
	st.Status = "stopped"
	st.PID = 0
	f.statuses[id] = st
	return st, nil
}

func (f *fakeRuntimeHost) Restart(id string) (services.ServiceStatus, error) {
	return f.Start(id)
}

func (f *fakeRuntimeHost) StartAll() []services.ServiceStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, st := range f.statuses {
		st.Status = "running"
		f.statuses[id] = st
	}
	out := make([]services.ServiceStatus, 0, len(f.statuses))
	for _, st := range f.statuses {
		out = append(out, st)
	}
	return out
}

func (f *fakeRuntimeHost) StopAll() []services.ServiceStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, st := range f.statuses {
		st.Status = "stopped"
		st.PID = 0
		f.statuses[id] = st
	}
	out := make([]services.ServiceStatus, 0, len(f.statuses))
	for _, st := range f.statuses {
		out = append(out, st)
	}
	return out
}

func (f *fakeRuntimeHost) RecentLogs(source string, limit int) []logs.Entry {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]logs.Entry, 0, len(f.entries))
	for _, e := range f.entries {
		if source != "" && e.Source != source {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func TestSupervisionHandlersAndEventFanOut(t *testing.T) {
	ep := testEndpoint(t, "supervision")
	ln, err := Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := NewServer(ServerConfig{Version: "3.4.0-test", Endpoint: ep})
	host := newFakeRuntimeHost()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := RegisterSupervisionHandlers(srv, host, cancel); err != nil {
		t.Fatalf("RegisterSupervisionHandlers: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	client := NewClient(ep, time.Second)
	list, err := client.ListServices(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListServices: len=%d err=%v", len(list), err)
	}

	started, err := client.StartService(ctx, "nginx")
	if err != nil || started.Status != "running" || started.PID != 9001 {
		t.Fatalf("StartService: %+v err=%v", started, err)
	}

	stopped, err := client.StopService(ctx, "nginx")
	if err != nil || stopped.Status != "stopped" {
		t.Fatalf("StopService: %+v err=%v", stopped, err)
	}

	restarted, err := client.RestartService(ctx, "nginx")
	if err != nil || restarted.Status != "running" {
		t.Fatalf("RestartService: %+v err=%v", restarted, err)
	}

	if all, err := client.StartAllServices(ctx); err != nil || len(all) != 2 {
		t.Fatalf("StartAllServices: len=%d err=%v", len(all), err)
	}
	if all, err := client.StopAllServices(ctx); err != nil || len(all) != 2 {
		t.Fatalf("StopAllServices: len=%d err=%v", len(all), err)
	}

	recent, err := client.RecentLogs(ctx, "nginx", 10)
	if err != nil || len(recent) != 1 || recent[0].Message != "ready" {
		t.Fatalf("RecentLogs: %+v err=%v", recent, err)
	}

	sub, err := client.Subscribe(ctx, []string{EventLogLive, EventServiceState})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Close() }()

	if err := srv.Publish(EventLogLive, logs.Entry{Source: "nginx", Level: "ok", Message: "reloaded"}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	select {
	case frame := <-sub.Events():
		var got logs.Entry
		if err := json.Unmarshal(frame.Params, &got); err != nil || got.Message != "reloaded" {
			t.Fatalf("unexpected event payload: %s err=%v", string(frame.Params), err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for logs:live event")
	}

	if err := client.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown RPC: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not shut down after daemon.shutdown RPC")
	}
}
