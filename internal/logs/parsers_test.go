package logs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRegisteredParsersIncludeCaddyAndSymfony(t *testing.T) {
	got := RegisteredParsers()
	for _, want := range []string{"auto", "plain", "json", "laravel", "nginx", "caddy", "symfony"} {
		if !slices.Contains(got, want) {
			t.Fatalf("expected RegisteredParsers() to include %q, got %v", want, got)
		}
	}
}

func TestParseCaddyAccessAndErrorLogs(t *testing.T) {
	accessRaw := `{"level":"info","ts":1766323200.5,"logger":"http.log.access.log0","msg":"handled request","request":{"remote_ip":"127.0.0.1","host":"shop.test","method":"GET","uri":"/api/orders?token=secret123"},"status":502,"duration":0.0423,"size":128}`
	e := parseCaddy("caddy.log", accessRaw)
	if e.Level != "err" {
		t.Fatalf("expected 502 status to elevate info to err, got %q", e.Level)
	}
	if !strings.Contains(e.Message, "GET shop.test/api/orders") || !strings.Contains(e.Message, "-> 502") || !strings.Contains(e.Message, "42.3ms") {
		t.Fatalf("unexpected Caddy access message: %q", e.Message)
	}
	if strings.Contains(e.Message, "secret123") || strings.Contains(e.Raw, "secret123") || strings.Contains(e.Details, "secret123") {
		t.Fatalf("expected token query secret redacted: msg=%q raw=%q", e.Message, e.Raw)
	}
	if e.Fields["method"] != "GET" || e.Fields["status"] != "502" || e.Fields["host"] != "shop.test" || e.Fields["logger"] != "http.log.access.log0" {
		t.Fatalf("unexpected Caddy fields: %+v", e.Fields)
	}
	if e.TSUnixMilli <= 0 || e.Details == "" {
		t.Fatalf("expected TSUnixMilli and pretty JSON details, got tsMilli=%d details=%q", e.TSUnixMilli, e.Details)
	}

	warnRaw := `{"level":"info","ts":1766323201.0,"logger":"http.log.access","msg":"handled request","request":{"method":"POST","uri":"/login"},"status":404,"duration":0.0025}`
	w := parseAuto("caddy.log", warnRaw)
	if w.Level != "warn" {
		t.Fatalf("expected 404 via auto parser to elevate to warn, got %q", w.Level)
	}
	if w.Fields["method"] != "POST" || w.Fields["status"] != "404" {
		t.Fatalf("expected auto parser to route Caddy JSON to Caddy parser, got %+v", w.Fields)
	}

	errRaw := `{"level":"error","ts":"2026-12-21T12:00:05Z","logger":"tls.obtain","msg":"could not get certificate","error":"dial tcp: connection refused","api_key":"topsecret-key"}`
	errEntry := parseAuto("caddy.log", errRaw)
	if errEntry.Level != "err" {
		t.Fatalf("expected err level, got %q", errEntry.Level)
	}
	if !strings.Contains(errEntry.Message, "[tls.obtain] could not get certificate: dial tcp: connection refused") {
		t.Fatalf("unexpected Caddy error message: %q", errEntry.Message)
	}
	if errEntry.Fields["api_key"] != "[REDACTED]" {
		t.Fatalf("expected api_key redacted, got %+v", errEntry.Fields)
	}

	// Non-JSON line falls back to plain.
	plain := parseCaddy("caddy.log", "WARNING: non-json fallback line")
	if plain.Level != "warn" || plain.Message != "WARNING: non-json fallback line" {
		t.Fatalf("unexpected non-json fallback: %+v", plain)
	}
}

func TestParseSymfonyMonologStructuredAndAuto(t *testing.T) {
	line := `[2026-12-21T14:22:03.123456+00:00] security.ERROR: Authentication failed {"user":"alice","password":"my-password","attempt":3} {"request_id":"req-77"}`
	e := parseSymfony("symfony.log", line)
	if e.Level != "err" {
		t.Fatalf("expected err level, got %q", e.Level)
	}
	if e.TS != "2026-12-21T14:22:03.123456+00:00" || e.TSUnixMilli <= 0 {
		t.Fatalf("expected parsed ISO timestamp, got ts=%q ms=%d", e.TS, e.TSUnixMilli)
	}
	if e.Message != "Authentication failed" {
		t.Fatalf("expected trailing JSON stripped from message, got %q", e.Message)
	}
	if e.Fields["channel"] != "security" || e.Fields["user"] != "alice" || e.Fields["attempt"] != "3" || e.Fields["request_id"] != "req-77" {
		t.Fatalf("unexpected Symfony fields: %+v", e.Fields)
	}
	if e.Fields["password"] != "[REDACTED]" || strings.Contains(e.Details, "my-password") {
		t.Fatalf("expected password redacted in fields and details: fields=%+v details=%q", e.Fields, e.Details)
	}
	if !strings.Contains(e.Details, `"context"`) || !strings.Contains(e.Details, `"extra"`) {
		t.Fatalf("expected pretty JSON details with context and extra, got %q", e.Details)
	}

	// Auto-detection for Symfony line with trailing [] and ISO timestamp.
	autoLine := `[2026-12-21T14:22:04.500000+00:00] request.INFO: Matched route "app_home" {"route":"app_home"} []`
	ae := parseAuto("dev.log", autoLine)
	if ae.Level != "info" || ae.Fields["channel"] != "request" || ae.Fields["route"] != "app_home" {
		t.Fatalf("expected auto parser to detect Symfony line, got %+v", ae)
	}
	if ae.Message != `Matched route "app_home"` {
		t.Fatalf("expected clean Symfony message, got %q", ae.Message)
	}

	// Empty trailing context & extra [] [] should not produce empty Details.
	emptyCtx := `[2026-12-21T14:22:05+00:00] app.WARNING: Cache miss [] []`
	ee := parseSymfony("dev.log", emptyCtx)
	if ee.Level != "warn" || ee.Message != "Cache miss" || ee.Details != "" || ee.Fields["channel"] != "app" {
		t.Fatalf("unexpected empty context Symfony entry: %+v", ee)
	}
}

func TestTailMergedFilesEightFilesMixedFormats(t *testing.T) {
	dir := t.TempDir()
	files := make([]string, 0, 8)
	samples := []struct {
		name string
		line string
		want string
	}{
		{"01-nginx.log", "2026/12/21 10:00:01 [error] 1#1: step-1\n", "step-1"},
		{"02-caddy.log", `{"level":"info","ts":"2026-12-21T10:00:02Z","logger":"http.log.access","msg":"handled request","request":{"method":"GET","uri":"/step-2"},"status":200}` + "\n", "/step-2"},
		{"03-symfony.log", `[2026-12-21T10:00:03.000000+00:00] app.INFO: step-3 {"k":"v"} []` + "\n", "step-3"},
		{"04-laravel.log", "[2026-12-21 10:00:04] local.WARNING: step-4\n", "step-4"},
		{"05-json.log", `{"timestamp":"2026-12-21T10:00:05Z","level":"info","msg":"step-5"}` + "\n", "step-5"},
		{"06-caddy-err.log", `{"level":"error","ts":"2026-12-21T10:00:06Z","logger":"tls.obtain","msg":"step-6"}` + "\n", "step-6"},
		{"07-symfony-err.log", `[2026-12-21T10:00:07+00:00] doctrine.ERROR: step-7 [] []` + "\n", "step-7"},
		{"08-laravel-err.log", "[2026-12-21 10:00:08] production.ERROR: step-8\n", "step-8"},
	}
	for _, s := range samples {
		p := filepath.Join(dir, s.name)
		if err := os.WriteFile(p, []byte(s.line), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, p)
	}

	entries, err := TailMergedFiles(files, 100)
	if err != nil {
		t.Fatalf("TailMergedFiles(8 files): %v", err)
	}
	if len(entries) != 8 {
		t.Fatalf("expected 8 merged entries, got %d", len(entries))
	}
	for i, s := range samples {
		if !strings.Contains(entries[i].Message, s.want) {
			t.Fatalf("entry[%d] = %q, want substring %q", i, entries[i].Message, s.want)
		}
	}
}

func TestPluginLogParserBoundsTimeoutAndRedaction(t *testing.T) {
	const name = "plugin:test-v5-parser"
	t.Cleanup(func() { UnregisterPluginLogParser(name) })

	if err := RegisterPluginLogParser(name, func(_ context.Context, src string, lines []string) ([]Entry, error) {
		out := make([]Entry, len(lines))
		for i, line := range lines {
			out[i] = Entry{
				TS:      "2026-12-26T00:00:00Z",
				Source:  src,
				Level:   "ERROR",
				Message: "parsed: " + line,
				Fields:  map[string]string{"password": "pw-secret-value", "ok": "yes"},
			}
		}
		return out, nil
	}); err != nil {
		t.Fatalf("RegisterPluginLogParser: %v", err)
	}
	if !slices.Contains(RegisteredPluginLogParsers(), name) {
		t.Fatalf("expected %q in RegisteredPluginLogParsers()", name)
	}

	got, err := ParseLinesWithPlugin(context.Background(), name, "app.log", []string{"boom token=ghp_1234567890abcdef1234567890abcdef1234"})
	if err != nil {
		t.Fatalf("ParseLinesWithPlugin: %v", err)
	}
	if len(got) != 1 || got[0].Level != "err" || got[0].Source != "app.log" {
		t.Fatalf("unexpected entry: %+v", got)
	}
	if strings.Contains(got[0].Message, "ghp_1234567890abcdef1234567890abcdef1234") || got[0].Fields["password"] != "[REDACTED]" {
		t.Fatalf("expected secrets redacted, got %+v", got[0])
	}

	// Oversized input rejected fail-closed.
	tooMany := make([]string, PluginLogParserMaxLines+1)
	if _, err := ParseLinesWithPlugin(context.Background(), name, "app.log", tooMany); err == nil {
		t.Fatal("expected error for input exceeding PluginLogParserMaxLines")
	}

	// Oversized output rejected fail-closed.
	if _, err := ParseLinesWithPluginFunc(context.Background(), "app.log", []string{"one"}, func(_ context.Context, _ string, _ []string) ([]Entry, error) {
		return []Entry{{Message: "a"}, {Message: "b"}}, nil
	}); err == nil {
		t.Fatal("expected error when plugin returns more entries than input lines")
	}

	// Hanging plugin ignoring ctx times out without blocking caller past PluginLogParserTimeout.
	start := time.Now()
	_, err = ParseLinesWithPluginFunc(context.Background(), "app.log", []string{"hang"}, func(_ context.Context, _ string, _ []string) ([]Entry, error) {
		time.Sleep(5 * time.Second)
		return nil, nil
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error from hanging plugin parser")
	}
	if elapsed > PluginLogParserTimeout+500*time.Millisecond {
		t.Fatalf("hanging plugin parser blocked for %v (limit ~%v)", elapsed, PluginLogParserTimeout)
	}
}
