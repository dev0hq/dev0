package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/config"
	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/services"
)

type stubServiceBackend struct {
	mu       sync.Mutex
	statuses map[string]services.ServiceStatus
	calls    []string
}

func newStubServiceBackend(tag string) *stubServiceBackend {
	return &stubServiceBackend{
		statuses: map[string]services.ServiceStatus{
			"nginx": {ID: "nginx", Name: "Nginx-" + tag, Status: "stopped"},
		},
	}
}

func (s *stubServiceBackend) ListStatuses() []services.ServiceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "list")
	out := make([]services.ServiceStatus, 0, len(s.statuses))
	for _, st := range s.statuses {
		out = append(out, st)
	}
	return out
}

func (s *stubServiceBackend) Start(id string) (services.ServiceStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "start:"+id)
	st := s.statuses[id]
	st.ID = id
	st.Status = "running"
	s.statuses[id] = st
	return st, nil
}

func (s *stubServiceBackend) Stop(id string) (services.ServiceStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "stop:"+id)
	st := s.statuses[id]
	st.ID = id
	st.Status = "stopped"
	s.statuses[id] = st
	return st, nil
}

func (s *stubServiceBackend) Restart(id string) (services.ServiceStatus, error) {
	return s.Start(id)
}

func (s *stubServiceBackend) StartAll() []services.ServiceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "start_all")
	return nil
}

func (s *stubServiceBackend) StopAll() []services.ServiceStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "stop_all")
	return nil
}

func (s *stubServiceBackend) RecentLogs(string, int) []logs.Entry { return nil }
func (s *stubServiceBackend) IsRemoteDaemon() bool                { return false }

func TestDaemonServiceBackendDelegationAndFallback(t *testing.T) {
	ep := testTopEndpoint(t)
	ln, err := daemon.Listen(ep)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	remoteHost := newStubServiceBackend("daemon")
	localFallback := newStubServiceBackend("local")

	srv := daemon.NewServer(daemon.ServerConfig{Version: "3.4.0-test", Endpoint: ep})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := daemon.RegisterSupervisionHandlers(srv, remoteHost, cancel); err != nil {
		t.Fatalf("RegisterSupervisionHandlers: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	enabled := false
	bridge := NewDaemonServiceBackend(ep, localFallback, func() bool { return enabled }, nil)

	// Disabled -> uses local fallback.
	if bridge.IsRemoteDaemon() {
		t.Fatal("expected IsRemoteDaemon=false when disabled")
	}
	if list := bridge.ListStatuses(); len(list) != 1 || list[0].Name != "Nginx-local" {
		t.Fatalf("expected local fallback when disabled, got %+v", list)
	}

	// Enabled -> delegates to live dev0d.
	enabled = true
	if !bridge.IsRemoteDaemon() {
		t.Fatal("expected IsRemoteDaemon=true when enabled and reachable")
	}
	if list := bridge.ListStatuses(); len(list) != 1 || list[0].Name != "Nginx-daemon" {
		t.Fatalf("expected daemon statuses when enabled, got %+v", list)
	}
	st, err := bridge.Start("nginx")
	if err != nil || st.Status != "running" || st.Name != "Nginx-daemon" {
		t.Fatalf("expected daemon Start, got %+v err=%v", st, err)
	}

	// Probe status & fan-out subscription.
	probe := ProbeDaemonStatus(config.DaemonConfig{Enabled: true}, ep)
	if !probe.Reachable || probe.Version != "3.4.0-test" {
		t.Fatalf("unexpected ProbeDaemonStatus: %+v", probe)
	}

	gotLog := make(chan logs.Entry, 1)
	gotState := make(chan daemon.ServiceStateEvent, 1)
	fanOut, err := StartDaemonFanOut(ctx, ep,
		func(e logs.Entry) { gotLog <- e },
		func(ev daemon.ServiceStateEvent) { gotState <- ev },
	)
	if err != nil {
		t.Fatalf("StartDaemonFanOut: %v", err)
	}
	defer fanOut.Close()

	_ = srv.Publish(daemon.EventLogLive, logs.Entry{Source: "nginx", Level: "ok", Message: "booted"})
	_ = srv.Publish(daemon.EventServiceState, daemon.ServiceStateEvent{ID: "nginx", Event: "started"})

	select {
	case e := <-gotLog:
		if e.Message != "booted" {
			t.Fatalf("unexpected log fanout: %+v", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for log fanout")
	}
	select {
	case ev := <-gotState:
		if ev.ID != "nginx" || ev.Event != "started" {
			t.Fatalf("unexpected state fanout: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for state fanout")
	}

	// Stop daemon -> graceful fallback to local backend.
	if err := StopDaemonProcess(ctx, ep); err != nil {
		t.Fatalf("StopDaemonProcess: %v", err)
	}
	select {
	case <-done: //nolint:errcheck
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not exit")
	}
	if list := bridge.ListStatuses(); len(list) != 1 || list[0].Name != "Nginx-local" {
		t.Fatalf("expected graceful fallback to local after daemon stops, got %+v", list)
	}
}
