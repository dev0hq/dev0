package app

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
	"github.com/dev0hq/dev0/internal/remote"
	"github.com/dev0hq/dev0/internal/store"
)

func setupRemotesStreamTest(t *testing.T, streamFn RemoteLogStreamRunner) (*RemotesModule, *logs.RingBuffer, *EventBus) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "remotes-stream.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	buf := logs.NewRingBuffer(200)
	bus := NewEventBus()
	mod := NewRemotesModule()
	if err := db.ApplyModuleMigrations(mod.Manifest().ID, mod.Migrations()); err != nil {
		t.Fatalf("ApplyModuleMigrations: %v", err)
	}
	if err := mod.Init(Deps{
		DB:      db,
		StopCtx: context.Background(),
		Bus:     bus,
		Log:     func(src, lvl, msg string) { buf.Append(src, lvl, msg) },
	}); err != nil {
		t.Fatalf("Init: %v", err)
	}
	mod.streamRunner = streamFn
	t.Cleanup(func() { _ = mod.Close() })
	return mod, buf, bus
}

func TestStreamRemoteLogsFailClosedAndRedacts(t *testing.T) {
	var startedCmd string
	var mu sync.Mutex
	release := make(chan struct{})

	mod, buf, bus := setupRemotesStreamTest(t, func(ctx context.Context, _ string, command string, onLine func(string)) error {
		mu.Lock()
		startedCmd = command
		mu.Unlock()
		onLine("2026-12-21T12:00:00Z boot ok token=ghp_123456789012345678901234")
		onLine("2026-12-21T12:00:01Z ERROR failed password=topsecret")
		select {
		case <-ctx.Done():
			return nil
		case <-release:
			return nil
		}
	})

	box := remote.Devbox{
		ID:         "app-dev",
		Name:       "App Dev",
		Host:       "dev.internal",
		Port:       22,
		User:       "ubuntu",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_1",
		Services:   []string{"api.service", "worker.service", "cron.service", "mail.service", "extra.service"},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote: %v", err)
	}

	// Untrusted devbox must fail closed.
	if _, err := mod.api.StreamRemoteLogs(box.ID, "api.service", 50); err == nil {
		t.Fatal("expected StreamRemoteLogs to reject untrusted devbox")
	}

	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatalf("TrustRemote: %v", err)
	}

	batchCh := make(chan RemoteLogBatchEvent, 4)
	unsub := Subscribe(bus, "remotes:log-batch", func(ev RemoteLogBatchEvent) {
		batchCh <- ev
	})
	defer unsub()

	info, err := mod.api.StreamRemoteLogs(box.ID, "api.service", 50)
	if err != nil {
		t.Fatalf("StreamRemoteLogs failed: %v", err)
	}
	if info.Source != "remote:app-dev:api.service" || !info.Active {
		t.Fatalf("unexpected stream info: %+v", info)
	}

	select {
	case ev := <-batchCh:
		if ev.Source != "remote:app-dev:api.service" || len(ev.Lines) != 2 {
			t.Fatalf("unexpected batch event: %+v", ev)
		}
		joined := strings.Join(ev.Lines, "\n")
		if strings.Contains(joined, "ghp_123456789012345678901234") || strings.Contains(joined, "topsecret") {
			t.Fatalf("expected secrets redacted in batch, got %q", joined)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for 250ms batched remotes:log-batch event")
	}

	entries := buf.Query("remote:app-dev:api.service", "all", "", 20)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries multiplexed into logs:live ring buffer, got %d", len(entries))
	}

	mu.Lock()
	cmd := startedCmd
	mu.Unlock()
	if !strings.Contains(cmd, "journalctl --user -u 'api.service' -f -n 50") {
		t.Fatalf("unexpected follow command: %q", cmd)
	}

	if err := mod.api.StopRemoteLogStream(info.StreamID); err != nil {
		t.Fatalf("StopRemoteLogStream: %v", err)
	}
	if list := mod.api.ListRemoteLogStreams(); len(list) != 0 {
		t.Fatalf("expected 0 active streams after stop, got %d", len(list))
	}
	close(release)
}

func TestStreamRemoteLogsMaxConcurrentLimit(t *testing.T) {
	mod, _, _ := setupRemotesStreamTest(t, func(ctx context.Context, _ string, _ string, _ func(string)) error {
		<-ctx.Done()
		return nil
	})

	box := remote.Devbox{
		ID:         "cap-dev",
		Name:       "Cap Dev",
		Host:       "dev.internal",
		Port:       22,
		User:       "ubuntu",
		Env:        "dev",
		Supervisor: remote.SupervisorSystemd,
		SSHHostID:  "ssh_1",
		Services:   []string{"s1.service", "s2.service", "s3.service", "s4.service", "s5.service"},
	}
	if _, err := mod.api.SaveRemote(box); err != nil {
		t.Fatalf("SaveRemote: %v", err)
	}
	if _, err := mod.api.TrustRemote(box.ID); err != nil {
		t.Fatalf("TrustRemote: %v", err)
	}

	for _, svc := range []string{"s1.service", "s2.service", "s3.service", "s4.service"} {
		if _, err := mod.api.StreamRemoteLogs(box.ID, svc, 20); err != nil {
			t.Fatalf("StreamRemoteLogs(%s) failed: %v", svc, err)
		}
	}

	if _, err := mod.api.StreamRemoteLogs(box.ID, "s5.service", 20); err == nil {
		t.Fatal("expected 5th concurrent stream to be rejected by maxRemoteLogStreams=4 cap")
	}

	if err := mod.api.StopRemoteLogStream("remote:cap-dev:s1.service"); err != nil {
		t.Fatalf("StopRemoteLogStream: %v", err)
	}
	if _, err := mod.api.StreamRemoteLogs(box.ID, "s5.service", 20); err != nil {
		t.Fatalf("expected 5th stream to succeed after freeing slot, got %v", err)
	}
}
