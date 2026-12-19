package logs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTailFileFoldsLaravelStackTraceAndRedacts(t *testing.T) {
	p := filepath.Join(t.TempDir(), "laravel.log")
	content := strings.Join([]string{
		`[2026-12-19 11:40:01] local.ERROR: DB connect failed password=secretpass`,
		`#0 /app/Db.php(12): connect()`,
		`#1 /app/index.php(8): boot()`,
	}, "\n")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("write log: %v", err)
	}
	entries, err := TailFile(p, "laravel", 50)
	if err != nil {
		t.Fatalf("TailFile: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 folded entry, got %d", len(entries))
	}
	if entries[0].Level != "err" {
		t.Fatalf("expected err level, got %q", entries[0].Level)
	}
	if strings.Contains(entries[0].Message, "secretpass") {
		t.Fatalf("expected secret redacted, got %q", entries[0].Message)
	}
	if !strings.Contains(entries[0].Details, "#0 /app/Db.php") {
		t.Fatalf("expected folded stack trace in Details, got %q", entries[0].Details)
	}
}

func TestRingBufferFiltersBySourceLevelAndRegex(t *testing.T) {
	rb := NewRingBuffer(10)
	rb.Append("nginx", "ok", "reloaded 4 vhosts")
	rb.Append("redis", "warn", "port 6379 busy")
	rb.Append("postgres", "err", "FATAL: disk full")

	got := rb.Query("redis", "warn", "6379", 20)
	if len(got) != 1 || got[0].Source != "redis" {
		t.Fatalf("unexpected query result: %#v", got)
	}
}

func TestJSONParserExtractsLevelAndPrettyDetails(t *testing.T) {
	e := parseJSON("api", `{"level":"error","msg":"timeout","ms":5001}`)
	if e.Level != "err" || e.Message != "timeout" || !strings.Contains(e.Details, "\n") {
		t.Fatalf("unexpected json entry: %#v", e)
	}
}

func TestJSONParserRedactsEscapedUnicodeKeysAndValues(t *testing.T) {
	e := parseJSON("api", `{"level":"info","msg":"login","\u0070assword":"supersecret123","nested":{"\u0074oken":"toksecret"}}`)
	if strings.Contains(e.Raw, "supersecret123") || strings.Contains(e.Details, "supersecret123") {
		t.Fatalf("expected unicode-escaped password redacted, got raw=%q details=%q", e.Raw, e.Details)
	}
	if strings.Contains(e.Raw, "toksecret") || strings.Contains(e.Details, "toksecret") {
		t.Fatalf("expected unicode-escaped nested token redacted, got raw=%q details=%q", e.Raw, e.Details)
	}
}

func TestRingBufferQueryLongSearchFallsBackSafely(t *testing.T) {
	rb := NewRingBuffer(5)
	longNeedle := strings.Repeat("a", maxSearchRegexBytes+20) + "[unclosed"
	rb.Append("app", "info", "prefix "+longNeedle+" suffix")
	got := rb.Query("all", "all", longNeedle, 10)
	if len(got) != 1 {
		t.Fatalf("expected substring fallback match for long search, got %d", len(got))
	}
}

func TestTailFileBackwardChunking(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.log")
	var b strings.Builder
	for i := 1; i <= 2000; i++ {
		fmt.Fprintf(&b, "line-%04d %s\n", i, strings.Repeat("x", 80))
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write big log: %v", err)
	}
	entries, err := TailFile(p, "plain", 5)
	if err != nil {
		t.Fatalf("TailFile: %v", err)
	}
	if len(entries) != 5 {
		t.Fatalf("expected 5 entries, got %d", len(entries))
	}
	if !strings.HasPrefix(entries[0].Message, "line-1996 ") || !strings.HasPrefix(entries[4].Message, "line-2000 ") {
		t.Fatalf("unexpected tail range: first=%q last=%q", entries[0].Message, entries[4].Message)
	}
}

func TestRingBufferWrapAndClear(t *testing.T) {
	rb := NewRingBuffer(3)
	rb.Append("app", "info", "m1")
	rb.Append("app", "info", "m2")
	rb.Append("app", "info", "m3")
	rb.Append("app", "info", "m4")

	got := rb.Query("all", "all", "", 10)
	if len(got) != 3 || got[0].Message != "m4" || got[2].Message != "m2" {
		t.Fatalf("unexpected wrapped entries: %#v", got)
	}

	rb.Clear()
	if after := rb.Query("all", "all", "", 10); len(after) != 0 {
		t.Fatalf("expected empty after Clear, got %#v", after)
	}
	for i, e := range rb.entries {
		if e.Message != "" || e.Raw != "" || e.ID != 0 {
			t.Fatalf("expected slot %d zeroed after Clear, got %#v", i, e)
		}
	}
}
