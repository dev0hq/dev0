package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dev0hq/dev0/internal/logs"
)

func TestNormalizeLogWatchKeyOSAware(t *testing.T) {
	dir := t.TempDir()
	mixed := filepath.Join(dir, "MixedCase.Log")
	lower := filepath.Join(dir, "mixedcase.log")

	winA := normalizeLogWatchKeyForOS("windows", mixed)
	winB := normalizeLogWatchKeyForOS("windows", lower)
	if winA != winB {
		t.Fatalf("expected case-insensitive watch key on windows: %q vs %q", winA, winB)
	}

	linuxA := normalizeLogWatchKeyForOS("linux", "/var/log/App/Error.log")
	linuxB := normalizeLogWatchKeyForOS("linux", "/var/log/App/error.log")
	if linuxA == linuxB {
		t.Fatalf("expected case-sensitive watch key on linux: %q vs %q", linuxA, linuxB)
	}

	darwinA := normalizeLogWatchKeyForOS("darwin", "/var/log/App/Error.log")
	darwinB := normalizeLogWatchKeyForOS("darwin", "/var/log/App/error.log")
	if darwinA == darwinB {
		t.Fatalf("expected case-sensitive watch key on darwin: %q vs %q", darwinA, darwinB)
	}
}

func TestWatchLogFilePreservesStructuredJSONFields(t *testing.T) {
	a, _ := newTestApp(t)
	logsAPI := testMod[*LogsModule](t, a, "logs").api

	logFile := filepath.Join(a.paths.LogsDir, "structured-watch.log")
	if err := os.WriteFile(logFile, []byte(""), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := logsAPI.WatchLogFile(logFile, "json"); err != nil {
		t.Fatalf("WatchLogFile: %v", err)
	}
	defer logsAPI.StopLogFileWatch(logFile)

	// Append a structured JSON line after the watch starts.
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"timestamp":"2026-12-21T12:00:00Z","level":"error","msg":"watch structured","request_id":"req-99","api_key":"secret-val"}` + "\n")
	_ = f.Close()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		res := logsAPI.QueryLogsV2(logs.QueryV2Options{Query: "level:>=err source:structured-watch.log request_id:req-99", Limit: 10})
		if res.Error != "" {
			t.Fatalf("QueryLogsV2 error: %s", res.Error)
		}
		entries := res.Entries
		if len(entries) > 0 {
			got := entries[0]
			if got.Message != "watch structured" {
				t.Fatalf("expected parsed Message, got %+v", got)
			}
			if got.Details == "" {
				t.Fatalf("expected pretty JSON Details preserved, got %+v", got)
			}
			if got.Fields["request_id"] != "req-99" {
				t.Fatalf("expected structured Fields preserved, got %+v", got.Fields)
			}
			if got.Fields["api_key"] != "[REDACTED]" {
				t.Fatalf("expected api_key redacted, got %+v", got.Fields)
			}
			if got.TS != "2026-12-21T12:00:00Z" || got.TSUnixMilli <= 0 {
				t.Fatalf("expected parsed TS and TSUnixMilli, got %+v", got)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for watched structured JSON entry in RingBuffer")
}

func TestLogsAPIListParsersAndTailMergedUpToEight(t *testing.T) {
	a, _ := newTestApp(t)
	logsAPI := testMod[*LogsModule](t, a, "logs").api

	parsers := logsAPI.ListLogParsers()
	if !slices.Contains(parsers, "caddy") || !slices.Contains(parsers, "symfony") {
		t.Fatalf("expected caddy and symfony in ListLogParsers(), got %v", parsers)
	}

	paths := make([]string, 0, 10)
	for i := 1; i <= 9; i++ {
		p := filepath.Join(a.paths.LogsDir, fmt.Sprintf("svc-%02d.log", i))
		line := fmt.Sprintf("[2026-12-21T11:00:%02d+00:00] app.INFO: entry-%d [] []\n", i, i)
		if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	// Duplicate the first file to verify deduplication before the 8-file cap.
	withDup := append([]string{paths[0]}, paths...)
	merged, err := logsAPI.TailMergedLogFiles(withDup, 100)
	if err != nil {
		t.Fatalf("TailMergedLogFiles: %v", err)
	}
	if len(merged) != 8 {
		t.Fatalf("expected exactly 8 merged entries (deduped and capped at 8 files), got %d", len(merged))
	}
	if merged[0].Message != "entry-1" || merged[7].Message != "entry-8" {
		t.Fatalf("unexpected merged range: first=%q last=%q", merged[0].Message, merged[7].Message)
	}
}
