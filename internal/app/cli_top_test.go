package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/daemon"
	"github.com/dev0hq/dev0/internal/services"
)

func testTopEndpoint(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\dev0-top-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	}
	dir, err := os.MkdirTemp("", "d0top-*")
	if err != nil {
		t.Fatalf("mkdtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func TestTopSnapshotAndFormatTable(t *testing.T) {
	healthy := true
	started := time.Now().UTC().Add(-2*time.Hour - 15*time.Minute).Format(time.RFC3339)
	deps := Deps{
		ListServiceStatuses: func() []services.ServiceStatus {
			return []services.ServiceStatus{
				{
					ID:           "mysql",
					Name:         "MySQL",
					Status:       "running",
					PID:          1234,
					ActivePort:   3306,
					MemoryMB:     128.5,
					CPUPercent:   1.4,
					ProcessCount: 2,
					StartedAt:    started,
					Healthy:      &healthy,
				},
				{
					ID:     "redis",
					Name:   "Redis",
					Status: "stopped",
				},
			}
		},
	}

	// Unreachable daemon path.
	unreachableEp := testTopEndpoint(t)
	snap := BuildTopSnapshotWithEndpoint(deps, unreachableEp)
	if snap.Daemon.Reachable {
		t.Fatal("expected daemon to be unreachable")
	}
	if snap.RunningCount != 1 || snap.TotalProcesses != 2 || snap.TotalMemoryMB != 128.5 {
		t.Fatalf("unexpected totals: %+v", snap)
	}
	table := FormatTopTable(snap)
	for _, want := range []string{"daemon: unreachable", "mysql", "running", "3306", "128.5", "ok", "redis"} {
		if !strings.Contains(table, want) {
			t.Errorf("table missing %q:\n%s", want, table)
		}
	}

	// Reachable daemon path.
	liveEp := testTopEndpoint(t)
	ln, err := daemon.Listen(liveEp)
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	srv := daemon.NewServer(daemon.ServerConfig{Version: "3.0.0-test", Endpoint: liveEp})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	liveSnap := BuildTopSnapshotWithEndpoint(deps, liveEp)
	if !liveSnap.Daemon.Reachable || liveSnap.Daemon.Version != "3.0.0-test" || liveSnap.Daemon.PID != os.Getpid() {
		t.Fatalf("unexpected live daemon info: %+v", liveSnap.Daemon)
	}
	liveTable := FormatTopTable(liveSnap)
	if !strings.Contains(liveTable, "daemon: running v3.0.0-test") {
		t.Errorf("expected live daemon header, got:\n%s", liveTable)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("daemon did not shut down")
	}
}
