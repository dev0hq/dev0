package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnalyticsSpillDBBelowAndAboveThreshold(t *testing.T) {
	if AnalyticsSpillThresholdBytes != 64<<20 {
		t.Fatalf("expected 64 MiB default spill threshold, got %d", AnalyticsSpillThresholdBytes)
	}

	// Below threshold: stays in memory with no disk file.
	memHandle, err := OpenAnalyticsSpillDB(1024, 2048)
	if err != nil {
		t.Fatalf("OpenAnalyticsSpillDB in-memory: %v", err)
	}
	if memHandle.Spilled || memHandle.Path != "" {
		t.Fatalf("expected in-memory handle, got %+v", memHandle)
	}
	if err := memHandle.Close(); err != nil {
		t.Fatalf("memHandle.Close: %v", err)
	}

	// Above threshold: spills to temp SQLite file and deletes it on Close (idempotent).
	spillHandle, err := OpenAnalyticsSpillDB(4096, 1024)
	if err != nil {
		t.Fatalf("OpenAnalyticsSpillDB spill: %v", err)
	}
	if !spillHandle.Spilled || spillHandle.Path == "" {
		t.Fatalf("expected spilled handle, got %+v", spillHandle)
	}
	if _, err := os.Stat(spillHandle.Path); err != nil {
		t.Fatalf("expected spill file to exist while open: %v", err)
	}
	if _, err := spillHandle.DB.Exec(`CREATE TABLE t (id INTEGER, v TEXT); INSERT INTO t VALUES (1, 'ok');`); err != nil {
		_ = spillHandle.Close()
		t.Fatalf("spill DB exec failed: %v", err)
	}
	var got string
	if err := spillHandle.DB.QueryRow(`SELECT v FROM t WHERE id = 1`).Scan(&got); err != nil || got != "ok" {
		_ = spillHandle.Close()
		t.Fatalf("spill DB query: got=%q err=%v", got, err)
	}
	spillPath := spillHandle.Path
	if err := spillHandle.Close(); err != nil {
		t.Fatalf("spillHandle.Close: %v", err)
	}
	if err := spillHandle.Close(); err != nil {
		t.Fatalf("second spillHandle.Close should be idempotent: %v", err)
	}
	if _, err := os.Stat(spillPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected spill file removed after Close, got err=%v", err)
	}

	// Error path via RunWithAnalyticsSpillDB must still remove temp file.
	var capturedPath string
	sentinel := errors.New("boom")
	err = RunWithAnalyticsSpillDB(4096, 1024, func(h *AnalyticsSpillHandle) error {
		capturedPath = h.Path
		if !h.Spilled || capturedPath == "" {
			t.Fatalf("expected spilled handle in callback")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error, got %v", err)
	}
	if _, statErr := os.Stat(capturedPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected spill file removed after callback error, got %v", statErr)
	}
}

func TestRunAnalyticsQueryRowsSpillsAndCleansUp(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "spill_src.csv")
	if err := os.WriteFile(csvPath, []byte("id,name\n1,Alice\n2,Bob\n3,Carol\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Isolate temp dir so we can assert zero leaked dev0-analytics-spill-*.sqlite files.
	tmpDir := t.TempDir()
	t.Setenv("TMP", tmpDir)
	t.Setenv("TEMP", tmpDir)
	t.Setenv("TMPDIR", tmpDir)

	var got []any
	_, _, err := runAnalyticsQueryRowsWithThreshold(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "items", Path: csvPath, Format: "csv"}},
		SQL:     "SELECT name FROM items ORDER BY CAST(id AS INTEGER)",
	}, 8, func(_ []string, row []any) error {
		got = append(got, row[0])
		return nil
	})
	if err != nil {
		t.Fatalf("runAnalyticsQueryRowsWithThreshold: %v", err)
	}
	if len(got) != 3 || got[0] != "Alice" || got[2] != "Carol" {
		t.Fatalf("unexpected spilled query rows: %#v", got)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dev0-analytics-spill-") {
			t.Fatalf("leaked spill temp file: %s", e.Name())
		}
	}

	// Error path (invalid SQL after spilling) must also clean up temp spill files.
	if _, _, err := runAnalyticsQueryRowsWithThreshold(context.Background(), FileAnalyticsRequest{
		Sources: []AnalyticsSourceSpec{{Table: "items", Path: csvPath, Format: "csv"}},
		SQL:     "SELECT nonexistent_col FROM items",
	}, 8, func([]string, []any) error { return nil }); err == nil {
		t.Fatal("expected SQL error for nonexistent_col")
	}
	entries, err = os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "dev0-analytics-spill-") {
			t.Fatalf("leaked spill temp file after query error: %s", e.Name())
		}
	}
}
