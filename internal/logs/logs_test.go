package logs

import (
	"context"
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

func TestJSONParserRedactsCompoundKeysAndDeepNesting(t *testing.T) {
	e := parseJSON("api", `{"level":"info","msg":"cfg","db_password":"pw1","auth_token":"tk2","x-api-key":"ak3","pwd":"pw4","pass":"pw5","bypass":"ok"}`)
	for _, secret := range []string{"pw1", "tk2", "ak3", "pw4", "pw5"} {
		if strings.Contains(e.Raw, secret) || strings.Contains(e.Details, secret) {
			t.Fatalf("expected compound secret %q redacted, got raw=%q", secret, e.Raw)
		}
	}
	if !strings.Contains(e.Raw, `"bypass":"ok"`) {
		t.Fatalf("expected non-secret bypass field preserved, got raw=%q", e.Raw)
	}
	en := parseJSON("api", `{"level":"info","msg":"cfg","password":12345,"token":["a","b"]}`)
	if strings.Contains(en.Raw, "12345") || strings.Contains(en.Raw, `"a"`) {
		t.Fatalf("expected non-string sensitive JSON values redacted, got raw=%q", en.Raw)
	}

	// Build JSON nested deeper than maxJSONPrettyDepth (32).
	deep := `{"password":"deepsecret"}`
	for i := 0; i < maxJSONPrettyDepth+4; i++ {
		deep = `{"n":` + deep + `}`
	}
	de := parseJSON("api", deep)
	if strings.Contains(de.Raw, "deepsecret") {
		t.Fatalf("expected deeply nested secret redacted/truncated, got raw=%q", de.Raw)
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

func TestRingBufferSubscribeCopyOnWrite(t *testing.T) {
	rb := NewRingBuffer(16)
	var got1, got2 []string
	u1 := rb.Subscribe(func(e Entry) { got1 = append(got1, e.Message) })
	u2 := rb.Subscribe(func(e Entry) { got2 = append(got2, e.Message) })
	rb.Append("app", "info", "first")
	u1()
	u1() // idempotent unsubscribe
	rb.Append("app", "info", "second")
	u2()
	rb.Append("app", "info", "third")

	if len(got1) != 1 || got1[0] != "first" {
		t.Fatalf("unexpected sub1 messages: %#v", got1)
	}
	if len(got2) != 2 || got2[0] != "first" || got2[1] != "second" {
		t.Fatalf("unexpected sub2 messages: %#v", got2)
	}
	if rb.subSnap != nil {
		t.Fatalf("expected subSnap cleared after all unsubscribed, got len=%d", len(rb.subSnap))
	}
}

func TestTailFileMultiChunkReusedBuffer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "multichunk.log")
	var b strings.Builder
	// > 192 KiB so TailFile reads at least 3 backward 64 KiB chunks.
	const totalLines = 2500
	pad := strings.Repeat("z", 80)
	for i := 1; i <= totalLines; i++ {
		fmt.Fprintf(&b, "line-%04d %s\n", i, pad)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write multichunk log: %v", err)
	}
	entries, err := TailFile(p, "plain", 1500)
	if err != nil {
		t.Fatalf("TailFile: %v", err)
	}
	if len(entries) != 1500 {
		t.Fatalf("expected 1500 entries, got %d", len(entries))
	}
	wantFirst := fmt.Sprintf("line-%04d %s", totalLines-1500+1, pad)
	wantLast := fmt.Sprintf("line-%04d %s", totalLines, pad)
	if entries[0].Message != wantFirst || entries[len(entries)-1].Message != wantLast {
		t.Fatalf("unexpected tail range: first=%q last=%q", entries[0].Message, entries[len(entries)-1].Message)
	}
}

func TestQueryWithOptionsRegexErrorAndMinLevel(t *testing.T) {
	rb := NewRingBuffer(16)
	rb.Append("svc", "debug", "trace message")
	rb.Append("svc", "info", "info message")
	rb.Append("svc", "warn", "warning message")
	rb.Append("svc", "err", "error boom")

	if _, err := rb.QueryWithOptions("all", "all", "all", "[unclosed", 50); err == nil {
		t.Fatal("expected invalid regex error")
	}

	got, err := rb.QueryWithOptions("all", "all", "warn", "", 50)
	if err != nil {
		t.Fatalf("QueryWithOptions minLevel: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 entries at minLevel=warn, got %d", len(got))
	}
}

func TestWatchFileRejectsNonRegularFile(t *testing.T) {
	dir := t.TempDir()
	err := WatchFile(context.Background(), dir, "plain", nil)
	if err == nil {
		t.Fatal("expected error when watching a directory")
	}
}
