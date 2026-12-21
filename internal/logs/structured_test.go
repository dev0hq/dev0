package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseJSONExtractsRedactedFields(t *testing.T) {
	raw := `{"level":"error","msg":"payment failed","request_id":"req-1","status":502,"ok":false,"api_key":"sk-secret-123"}`
	e := parseJSON("api", raw)
	if e.Level != "err" || e.Message != "payment failed" {
		t.Fatalf("unexpected entry: %+v", e)
	}
	if e.Fields["request_id"] != "req-1" || e.Fields["status"] != "502" || e.Fields["ok"] != "false" {
		t.Fatalf("unexpected fields: %+v", e.Fields)
	}
	if e.Fields["api_key"] != "[REDACTED]" {
		t.Fatalf("expected api_key redacted, got %q", e.Fields["api_key"])
	}
}

func TestGroupErrorsNormalizesDynamicValues(t *testing.T) {
	entries := []Entry{
		{TS: "10:00:01", Source: "php", Level: "err", Message: "Undefined index for user 123 at /app/foo.php:42"},
		{TS: "10:00:05", Source: "php", Level: "err", Message: "Undefined index for user 999 at /app/foo.php:88"},
		{TS: "10:00:06", Source: "php", Level: "info", Message: "ignored info line"},
		{TS: "10:00:07", Source: "nginx", Level: "warn", Message: "upstream timed out id=550e8400-e29b-41d4-a716-446655440000"},
	}
	groups := GroupErrors(entries)
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d: %+v", len(groups), groups)
	}
	if groups[0].Count != 2 || groups[0].Source != "php" {
		t.Fatalf("expected top group php count=2, got %+v", groups[0])
	}
	if groups[0].FirstTS != "10:00:01" || groups[0].LastTS != "10:00:05" {
		t.Fatalf("unexpected timestamps: %+v", groups[0])
	}
}

func TestTailMergedFilesSortsByTimestamp(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.log")
	f2 := filepath.Join(dir, "b.log")
	if err := os.WriteFile(f1, []byte("[2026-12-20 10:00:01] local.INFO: first\n[2026-12-20 10:00:03] local.ERROR: third\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("[2026-12-20 10:00:02] local.WARNING: second\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := TailMergedFiles([]string{f1, f2}, 50)
	if err != nil {
		t.Fatalf("TailMergedFiles: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if entries[0].Message != "first" || entries[1].Message != "second" || entries[2].Message != "third" {
		t.Fatalf("unexpected merge order: %+v", entries)
	}
}

func TestTailMergedFilesSortsMixedTimestampFormatsChronologically(t *testing.T) {
	dir := t.TempDir()
	laravelLog := filepath.Join(dir, "laravel.log")
	nginxLog := filepath.Join(dir, "nginx.log")
	jsonLog := filepath.Join(dir, "app.jsonl")

	// Note: lexicographically "2026/12/20..." > "2026-12-20..." because '/' > '-',
	// so chronological sorting MUST use TSUnixMilli instead of raw string comparison.
	if err := os.WriteFile(laravelLog, []byte("[2026-12-20 10:00:03] local.ERROR: laravel-third\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nginxLog, []byte("2026/12/20 10:00:01 [error] 1#1: nginx-first\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jsonLog, []byte(`{"timestamp":"2026-12-20T10:00:02Z","level":"warn","msg":"json-second","req":"abc"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	entries, err := TailMergedFiles([]string{laravelLog, nginxLog, jsonLog}, 50)
	if err != nil {
		t.Fatalf("TailMergedFiles: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	if !strings.Contains(entries[0].Message, "nginx-first") ||
		entries[1].Message != "json-second" ||
		entries[2].Message != "laravel-third" {
		t.Fatalf("unexpected chronological order: %+v", entries)
	}
	if entries[0].TSUnixMilli >= entries[1].TSUnixMilli || entries[1].TSUnixMilli >= entries[2].TSUnixMilli {
		t.Fatalf("expected strictly increasing TSUnixMilli, got %d, %d, %d",
			entries[0].TSUnixMilli, entries[1].TSUnixMilli, entries[2].TSUnixMilli)
	}
}

func TestRingBufferAppendEntryPreservesStructuredFieldsAndRedacts(t *testing.T) {
	rb := NewRingBuffer(16)
	parsed := parseJSON("api.log", `{"timestamp":"2026-12-20T10:00:05Z","level":"error","msg":"db failed password=topsecret","request_id":"req-42","token":"tok-123"}`)
	parsed.Fingerprint = "fp-abc123"
	got := rb.AppendEntry(parsed)

	if got.ID == 0 || got.TS != "2026-12-20T10:00:05Z" || got.TSUnixMilli <= 0 {
		t.Fatalf("expected preserved timestamp fields, got %+v", got)
	}
	if got.Fingerprint != "fp-abc123" {
		t.Fatalf("expected Fingerprint preserved, got %q", got.Fingerprint)
	}
	if got.Details == "" || got.Fields["request_id"] != "req-42" {
		t.Fatalf("expected Details and Fields preserved, got details=%q fields=%+v", got.Details, got.Fields)
	}
	if got.Fields["token"] != "[REDACTED]" || strings.Contains(got.Message, "topsecret") || strings.Contains(got.Details, "tok-123") {
		t.Fatalf("expected secrets redacted, got %+v", got)
	}

	// Mutating caller map after AppendEntry must not mutate stored ring entry.
	parsed.Fields["request_id"] = "mutated"
	queried := rb.Query("api.log", "err", "", 10)
	if len(queried) != 1 || queried[0].Fields["request_id"] != "req-42" {
		t.Fatalf("expected cloned immutable Fields in RingBuffer, got %+v", queried)
	}
}
