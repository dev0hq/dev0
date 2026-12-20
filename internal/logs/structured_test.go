package logs

import (
	"os"
	"path/filepath"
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
