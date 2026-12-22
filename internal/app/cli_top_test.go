package app

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

func TestTopWatchSparklineAndInteractiveLoop(t *testing.T) {
	spark := RenderSparkline([]float64{0, 25, 50, 75, 100}, 5)
	if len([]rune(spark)) != 5 || !strings.HasPrefix(spark, "▁") || !strings.HasSuffix(spark, "█") {
		t.Fatalf("unexpected sparkline %q", spark)
	}

	var mu sync.Mutex
	mysqlRunning := true
	restarted := ""
	toggled := ""

	pr, pw := io.Pipe()
	var out bytes.Buffer

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	go func() {
		time.Sleep(30 * time.Millisecond)
		// Toggle stop on mysql ('s'), move down ('j'), restart redis ('r'), tail logs ('l'), quit ('q').
		_, _ = pw.Write([]byte("s"))
		time.Sleep(25 * time.Millisecond)
		_, _ = pw.Write([]byte("j"))
		time.Sleep(25 * time.Millisecond)
		_, _ = pw.Write([]byte("r"))
		time.Sleep(25 * time.Millisecond)
		_, _ = pw.Write([]byte("l"))
		time.Sleep(25 * time.Millisecond)
		_, _ = pw.Write([]byte("q"))
		_ = pw.Close()
	}()

	snap, err := RunTopWatch(ctx, TopWatchOptions{
		Interval: 20 * time.Millisecond,
		Out:      &out,
		In:       pr,
		SnapshotFn: func() TopSnapshot {
			mu.Lock()
			defer mu.Unlock()
			status := "stopped"
			if mysqlRunning {
				status = "running"
			}
			return TopSnapshot{
				Timestamp:     "2026-12-21T12:00:00Z",
				AppVersion:    "3.4.0",
				RunningCount:  1,
				TotalMemoryMB: 128.0,
				TotalCPUPct:   12.5,
				Services: []TopServiceRow{
					{ID: "mysql", Name: "MySQL", Status: status, MemoryMB: 100, CPUPercent: 10},
					{ID: "redis", Name: "Redis", Status: "running", MemoryMB: 28, CPUPercent: 2.5},
				},
			}
		},
		StartStopFn: func(id string, currentlyRunning bool) error {
			mu.Lock()
			defer mu.Unlock()
			toggled = fmt.Sprintf("%s:%v", id, currentlyRunning)
			if id == "mysql" {
				mysqlRunning = !currentlyRunning
			}
			return nil
		},
		RestartFn: func(id string) error {
			mu.Lock()
			defer mu.Unlock()
			restarted = id
			return nil
		},
		TailLogFn: func(id string, limit int) []string {
			return []string{"[12:00:00] ok: " + id + " ping pong"}
		},
	})
	if err != nil {
		t.Fatalf("RunTopWatch: %v", err)
	}
	if len(snap.Services) != 2 {
		t.Fatalf("expected final snapshot with 2 services, got %+v", snap)
	}
	mu.Lock()
	gotToggled, gotRestarted := toggled, restarted
	mu.Unlock()
	if gotToggled != "mysql:true" {
		t.Errorf("expected mysql stop toggle, got %q", gotToggled)
	}
	if gotRestarted != "redis" {
		t.Errorf("expected redis restart after j+r, got %q", gotRestarted)
	}
	rendered := out.String()
	for _, want := range []string{"dev0 top --watch", "LOGS (redis)", "redis ping pong", "[s] start/stop"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("watch output missing %q", want)
		}
	}
}
